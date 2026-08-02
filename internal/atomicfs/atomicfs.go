package atomicfs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"git.tyss.io/cj3636/dman/internal/plan"
)

var (
	// ErrBatchClosed is returned when a completed or closed Batch is reused.
	ErrBatchClosed = errors.New("atomicfs: batch is closed")
	// ErrDuplicateTarget is returned when two operations name the same target.
	ErrDuplicateTarget = errors.New("atomicfs: duplicate target")
	// ErrInvalidState is returned for a malformed size, digest, or file mode.
	ErrInvalidState = errors.New("atomicfs: invalid file state")
	// ErrContentMismatch means staged bytes do not match their declared state.
	ErrContentMismatch = errors.New("atomicfs: content does not match desired state")
	// ErrPreconditionFailed means a target differs from its expected state.
	ErrPreconditionFailed = errors.New("atomicfs: target precondition failed")
	// ErrSymlink is returned when a target or one of its parents is a symlink.
	ErrSymlink = errors.New("atomicfs: symlink paths are not allowed")
	// ErrSpecialFile is returned for a directory or non-regular target.
	ErrSpecialFile = errors.New("atomicfs: target is not a regular file")

	removeArtifact  = removeFile
	rollbackReplace = replaceFile
)

type operationKind uint8

const (
	operationGuard operationKind = iota
	operationWrite
	operationDelete
)

type operation struct {
	kind     operationKind
	path     string
	key      string
	expected *plan.FileState
	desired  *plan.FileState
	staged   string
	backup   string
	applied  bool
	// retainBackup marks the only known pre-operation copy after a rollback
	// restore failed. Cleanup and Close must never delete this recovery file.
	retainBackup bool
}

// Batch holds a one-shot set of guarded file operations. Its methods are safe
// for concurrent callers, although staging is serialized to keep Close simple.
type Batch struct {
	mu          sync.Mutex
	operations  map[string]*operation
	createdDirs map[string]string
	closed      bool
	cleanupErr  error
}

// NewBatch returns an empty transaction batch. The zero value is also usable.
func NewBatch() *Batch {
	return &Batch{
		operations:  make(map[string]*operation),
		createdDirs: make(map[string]string),
	}
}

// Guard requires target to equal expected when Commit begins. A nil expected
// state means the target must be absent. Guard never mutates the target.
func (b *Batch) Guard(target string, expected *plan.FileState) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	abs, key, err := b.prepareOperation(target, expected)
	if err != nil {
		return err
	}
	b.operations[key] = &operation{
		kind:     operationGuard,
		path:     abs,
		key:      key,
		expected: cloneState(expected),
	}
	return nil
}

// Write stages r in target's directory and verifies its exact size and SHA-256
// before adding the operation. expected may be nil to require target absence.
// Updates preserve destination permissions. Creates use owner-only 0600, or
// 0400 when the source is read-only, so transfers never widen access merely
// because source and destination filesystems represent modes differently.
func (b *Batch) Write(ctx context.Context, target string, expected *plan.FileState, desired plan.FileState, r io.Reader) error {
	if ctx == nil {
		return errors.New("atomicfs: nil context")
	}
	if r == nil {
		return errors.New("atomicfs: nil write reader")
	}
	if err := validateState(&desired); err != nil {
		return fmt.Errorf("desired state: %w", err)
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	abs, key, err := b.prepareOperation(target, expected)
	if err != nil {
		return err
	}
	createdDirs, err := ensureParentDirectories(filepath.Dir(abs))
	if err != nil {
		_ = removeEmptyDirectories(createdDirs)
		return fmt.Errorf("prepare parent directories for %q: %w", abs, err)
	}
	if _, err := validateTarget(abs); err != nil {
		_ = removeEmptyDirectories(createdDirs)
		return err
	}
	effectiveDesired := desired
	if expected == nil {
		effectiveDesired.Mode = safeCreateMode(desired.Mode)
	} else {
		effectiveDesired.Mode = expected.Mode
	}
	staged, err := stageContent(ctx, filepath.Dir(abs), ".dman-stage-", effectiveDesired, r)
	if err != nil {
		_ = removeEmptyDirectories(createdDirs)
		return fmt.Errorf("stage %q: %w", abs, err)
	}
	b.rememberCreatedDirectories(createdDirs)
	desiredCopy := effectiveDesired
	b.operations[key] = &operation{
		kind:     operationWrite,
		path:     abs,
		key:      key,
		expected: cloneState(expected),
		desired:  &desiredCopy,
		staged:   staged,
	}
	return nil
}

// Delete removes target during Commit if it still equals expected. Deleting an
// expected-absent target is invalid; use Guard(target, nil) for that assertion.
func (b *Batch) Delete(target string, expected *plan.FileState) error {
	if expected == nil {
		return fmt.Errorf("delete expected state: %w", ErrInvalidState)
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	abs, key, err := b.prepareOperation(target, expected)
	if err != nil {
		return err
	}
	b.operations[key] = &operation{
		kind:     operationDelete,
		path:     abs,
		key:      key,
		expected: cloneState(expected),
	}
	return nil
}

func (b *Batch) prepareOperation(target string, expected *plan.FileState) (string, string, error) {
	if b.closed {
		return "", "", ErrBatchClosed
	}
	if err := validateState(expected); err != nil {
		return "", "", fmt.Errorf("expected state: %w", err)
	}
	abs, err := validateTarget(target)
	if err != nil {
		return "", "", err
	}
	key := targetKey(abs)
	if b.operations == nil {
		b.operations = make(map[string]*operation)
	}
	if _, exists := b.operations[key]; exists {
		return "", "", fmt.Errorf("%w: %s", ErrDuplicateTarget, abs)
	}
	return abs, key, nil
}

// Commit applies the batch. The Batch is closed after every Commit attempt,
// successful or not. Cancellation is honored until all preconditions and
// staged files have been verified. Once mutation preparation begins, Commit
// uses a non-cancelable context so it can either finish or roll back.
func (b *Batch) Commit(ctx context.Context) error {
	if ctx == nil {
		return errors.New("atomicfs: nil context")
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return ErrBatchClosed
	}
	operations := b.sortedOperations()

	// Nothing has been mutated yet. Any error in this phase simply abandons the
	// staged files and leaves every target untouched.
	for _, op := range operations {
		if err := Verify(ctx, op.path, op.expected); err != nil {
			return b.abort(fmt.Errorf("verify precondition for %q: %w", op.path, err))
		}
		if op.kind == operationWrite {
			if err := Verify(ctx, op.staged, op.desired); err != nil {
				return b.abort(fmt.Errorf("verify staged content for %q: %w", op.path, err))
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return b.abort(err)
	}

	// Commit starts here. Backups and all subsequent verification deliberately
	// ignore cancellation so interruption cannot strand a half-applied batch.
	commitCtx := context.Background()
	for _, op := range operations {
		if op.kind == operationGuard || op.expected == nil {
			continue
		}
		backup, err := backupTarget(commitCtx, op.path, *op.expected)
		if err != nil {
			return b.abort(fmt.Errorf("prepare rollback backup for %q: %w", op.path, err))
		}
		op.backup = backup
	}

	for _, op := range operations {
		if op.kind == operationGuard {
			continue
		}
		// Recheck after backup creation, immediately before mutation.
		if err := Verify(commitCtx, op.path, op.expected); err != nil {
			return b.failAndRollback(operations, fmt.Errorf("recheck precondition for %q: %w", op.path, err))
		}
		var err error
		restoreMode, prepareErr := prepareTargetMutation(op.path, op.expected)
		if prepareErr != nil {
			return b.failAndRollback(operations, fmt.Errorf("prepare operation on %q: %w", op.path, prepareErr))
		}
		switch op.kind {
		case operationWrite:
			err = commitReplace(op.staged, op.path)
			if err == nil {
				op.staged = ""
			}
		case operationDelete:
			err = commitRemove(op.path)
		}
		if err != nil {
			if restoreMode != nil {
				err = errors.Join(err, restoreMode())
			}
			return b.failAndRollback(operations, fmt.Errorf("apply operation to %q: %w", op.path, err))
		}
		op.applied = true
	}

	for _, op := range operations {
		want := op.expected
		switch op.kind {
		case operationWrite:
			want = op.desired
		case operationDelete:
			want = nil
		}
		if err := Verify(commitCtx, op.path, want); err != nil {
			return b.failAndRollback(operations, fmt.Errorf("verify committed state for %q: %w", op.path, err))
		}
	}

	b.closed = true
	// Directories containing committed creates are part of the final state, not
	// transaction artifacts. Close must not remove them.
	b.createdDirs = nil
	// The transaction outcome is already fully applied and verified in this
	// process. Cleanup failure must not turn that success into an ambiguous
	// error that callers might retry. Retain the artifact path and expose the
	// CleanupError; Close retries the cleanup.
	b.cleanupErr = b.cleanupArtifacts()
	return nil
}

func (b *Batch) sortedOperations() []*operation {
	operations := make([]*operation, 0, len(b.operations))
	for _, op := range b.operations {
		operations = append(operations, op)
	}
	sort.Slice(operations, func(i, j int) bool {
		return operations[i].key < operations[j].key
	})
	return operations
}

func (b *Batch) abort(cause error) error {
	b.closed = true
	if cleanupErr := b.cleanupAll(); cleanupErr != nil {
		return errors.Join(cause, cleanupErr)
	}
	return cause
}

func (b *Batch) failAndRollback(operations []*operation, cause error) error {
	rollbackErr := rollback(operations)
	b.closed = true
	cleanupErr := b.cleanupAll()
	return errors.Join(cause, rollbackErr, cleanupErr)
}

func rollback(operations []*operation) error {
	var rollbackErrors []error
	for i := len(operations) - 1; i >= 0; i-- {
		op := operations[i]
		if !op.applied {
			continue
		}
		// Another actor may already have restored the exact pre-operation
		// state. Treat that as recovered: do not touch the target, and allow the
		// now-redundant rollback backup to be cleaned normally.
		if err := Verify(context.Background(), op.path, op.expected); err == nil {
			op.applied = false
			continue
		}
		var appliedState *plan.FileState
		switch op.kind {
		case operationWrite:
			appliedState = op.desired
		case operationDelete:
			appliedState = nil
		default:
			rollbackErrors = append(rollbackErrors, fmt.Errorf("undo %q: invalid applied operation kind %d", op.path, op.kind))
			continue
		}
		if err := Verify(context.Background(), op.path, appliedState); err != nil {
			if op.backup != "" {
				op.retainBackup = true
				rollbackErrors = append(rollbackErrors, fmt.Errorf(
					"refuse to undo %q because it no longer matches dman's applied state: %w; recovery backup retained at %q",
					op.path, err, op.backup))
			} else {
				rollbackErrors = append(rollbackErrors, fmt.Errorf(
					"refuse to undo %q because it no longer matches dman's applied state: %w; original state was absent and no recovery backup exists",
					op.path, err))
			}
			continue
		}
		restoreMode, err := prepareTargetMutation(op.path, appliedState)
		if err != nil {
			if op.backup != "" {
				op.retainBackup = true
				rollbackErrors = append(rollbackErrors, fmt.Errorf(
					"prepare to undo %q: %w; recovery backup retained at %q", op.path, err, op.backup))
			} else {
				rollbackErrors = append(rollbackErrors, fmt.Errorf("prepare to undo %q: %w", op.path, err))
			}
			continue
		}
		if op.expected == nil {
			if err := os.Remove(op.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				if restoreMode != nil {
					err = errors.Join(err, restoreMode())
				}
				rollbackErrors = append(rollbackErrors, fmt.Errorf("remove newly created %q: %w", op.path, err))
				continue
			}
		} else {
			if op.backup == "" {
				rollbackErrors = append(rollbackErrors, fmt.Errorf("restore %q: rollback backup is missing", op.path))
				continue
			}
			if err := rollbackReplace(op.backup, op.path); err != nil {
				if restoreMode != nil {
					err = errors.Join(err, restoreMode())
				}
				op.retainBackup = true
				rollbackErrors = append(rollbackErrors, fmt.Errorf(
					"restore %q: %w; recovery backup retained at %q", op.path, err, op.backup))
				continue
			}
			op.backup = ""
		}
		op.applied = false
	}

	for _, op := range operations {
		if err := Verify(context.Background(), op.path, op.expected); err != nil {
			rollbackErrors = append(rollbackErrors, fmt.Errorf("verify rollback for %q: %w", op.path, err))
		}
	}
	return errors.Join(rollbackErrors...)
}

func backupTarget(ctx context.Context, target string, expected plan.FileState) (string, error) {
	f, err := os.Open(target)
	if err != nil {
		return "", err
	}
	defer f.Close()
	backup, err := stageContent(ctx, filepath.Dir(target), ".dman-backup-", expected, f)
	if err != nil {
		return "", err
	}
	if err := Verify(ctx, backup, &expected); err != nil {
		_ = removeFile(backup)
		return "", err
	}
	return backup, nil
}

// CleanupError reports an artifact-cleanup error observed after Commit had
// fully applied and verified the transaction in the running process. Such an
// error never changes Commit's success result. Close retries the cleanup and
// updates this value.
func (b *Batch) CleanupError() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cleanupErr
}

// Close abandons the batch and removes staged files. It is idempotent. A
// committed Batch may retain an artifact only when its earlier cleanup failed;
// Close retries that cleanup.
func (b *Batch) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.cleanupErr = b.cleanupAll()
	return b.cleanupErr
}

func (b *Batch) cleanupAll() error {
	artifactErr := b.cleanupArtifacts()
	directoryErr := b.cleanupCreatedDirectories()
	return errors.Join(artifactErr, directoryErr)
}

func (b *Batch) cleanupArtifacts() error {
	var cleanupErrors []error
	for _, op := range b.sortedOperations() {
		artifacts := []struct {
			path   *string
			retain bool
		}{
			{path: &op.staged},
			{path: &op.backup, retain: op.retainBackup},
		}
		for _, artifact := range artifacts {
			if artifact.retain {
				continue
			}
			if *artifact.path == "" {
				continue
			}
			if err := removeArtifact(*artifact.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				cleanupErrors = append(cleanupErrors, fmt.Errorf("remove artifact %q: %w", *artifact.path, err))
				continue
			}
			*artifact.path = ""
		}
	}
	return errors.Join(cleanupErrors...)
}

func (b *Batch) rememberCreatedDirectories(directories []string) {
	if b.createdDirs == nil {
		b.createdDirs = make(map[string]string)
	}
	for _, directory := range directories {
		b.createdDirs[targetKey(directory)] = directory
	}
}

func (b *Batch) cleanupCreatedDirectories() error {
	directories := make([]string, 0, len(b.createdDirs))
	for _, directory := range b.createdDirs {
		directories = append(directories, directory)
	}
	err := removeEmptyDirectories(directories)
	if err == nil {
		b.createdDirs = nil
	}
	return err
}

// Inspect returns target's size, SHA-256, and portable permission bits. It
// returns (nil, nil) for an absent target. Symlinks, symlink parents,
// directories, and special files are rejected.
func Inspect(ctx context.Context, target string) (*plan.FileState, error) {
	if ctx == nil {
		return nil, errors.New("atomicfs: nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	abs, err := validateTarget(target)
	if err != nil {
		return nil, err
	}
	before, err := os.Lstat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if before.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: %s", ErrSymlink, abs)
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", ErrSpecialFile, abs)
	}

	f, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !sameFileSnapshot(before, opened) || !opened.Mode().IsRegular() {
		return nil, fmt.Errorf("atomicfs: target changed while opening: %s", abs)
	}
	inspectBeforeRead(abs)

	h := sha256.New()
	size, err := copyWithContext(ctx, h, f)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil {
		return nil, err
	}
	current, err := os.Lstat(abs)
	if err != nil {
		return nil, fmt.Errorf("atomicfs: target changed while inspecting %s: %w", abs, err)
	}
	if !sameFileSnapshot(opened, after) || !sameFileSnapshot(after, current) || after.Size() != size {
		return nil, fmt.Errorf("atomicfs: target changed while inspecting: %s", abs)
	}
	return &plan.FileState{
		Size:   size,
		SHA256: hex.EncodeToString(h.Sum(nil)),
		Mode:   uint32(after.Mode().Perm()),
	}, nil
}

// Verify compares target with expected. A nil expected state requires absence.
func Verify(ctx context.Context, target string, expected *plan.FileState) error {
	if err := validateState(expected); err != nil {
		return err
	}
	actual, err := Inspect(ctx, target)
	if err != nil {
		return err
	}
	if !sameState(expected, actual) {
		return &PreconditionError{
			Path:     target,
			Expected: cloneState(expected),
			Actual:   cloneState(actual),
		}
	}
	return nil
}

// PreconditionError describes an expected/actual state mismatch.
type PreconditionError struct {
	Path     string
	Expected *plan.FileState
	Actual   *plan.FileState
}

func (e *PreconditionError) Error() string {
	return fmt.Sprintf("%v: %s", ErrPreconditionFailed, e.Path)
}

func (e *PreconditionError) Unwrap() error { return ErrPreconditionFailed }

func validateState(state *plan.FileState) error {
	if state == nil {
		return nil
	}
	if err := plan.ValidateFileState(*state); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidState, err)
	}
	return nil
}

func sameState(expected, actual *plan.FileState) bool {
	if expected == nil || actual == nil {
		return expected == nil && actual == nil
	}
	return expected.Size == actual.Size &&
		expected.SHA256 == actual.SHA256 &&
		normalizeMode(expected.Mode) == normalizeMode(actual.Mode)
}

func cloneState(state *plan.FileState) *plan.FileState {
	if state == nil {
		return nil
	}
	copy := *state
	return &copy
}

func safeCreateMode(source uint32) uint32 {
	if source&0o200 == 0 {
		return 0o400
	}
	return 0o600
}

func stageContent(ctx context.Context, dir, prefix string, state plan.FileState, r io.Reader) (string, error) {
	if err := validateState(&state); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, prefix)
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = tmp.Close()
			_ = removeFile(tmpPath)
		}
	}()

	h := sha256.New()
	size, err := copyStaged(ctx, tmp, h, r, state.Size)
	if err != nil {
		return "", err
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if size != state.Size || digest != state.SHA256 {
		return "", fmt.Errorf("%w: got size=%d sha256=%s, want size=%d sha256=%s", ErrContentMismatch, size, digest, state.Size, state.SHA256)
	}
	if err := tmp.Chmod(fs.FileMode(state.Mode)); err != nil {
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	keep = true
	return tmpPath, nil
}

func copyStaged(ctx context.Context, dst io.Writer, hash io.Writer, src io.Reader, expectedSize int64) (int64, error) {
	buf := make([]byte, 64*1024)
	var total int64
	zeroReads := 0
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, readErr := src.Read(buf)
		if err := ctx.Err(); err != nil {
			return total, err
		}
		if n > 0 {
			zeroReads = 0
			if int64(n) > expectedSize-total {
				return total, fmt.Errorf("%w: input exceeds declared size %d", ErrContentMismatch, expectedSize)
			}
			if err := writeFull(dst, buf[:n]); err != nil {
				return total, err
			}
			if err := writeFull(hash, buf[:n]); err != nil {
				return total, err
			}
			total += int64(n)
		} else if readErr == nil {
			zeroReads++
			if zeroReads >= 100 {
				return total, io.ErrNoProgress
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return total, readErr
		}
	}
	return total, nil
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buf := make([]byte, 64*1024)
	var total int64
	zeroReads := 0
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, readErr := src.Read(buf)
		if err := ctx.Err(); err != nil {
			return total, err
		}
		if n > 0 {
			zeroReads = 0
			if err := writeFull(dst, buf[:n]); err != nil {
				return total, err
			}
			total += int64(n)
		} else if readErr == nil {
			zeroReads++
			if zeroReads >= 100 {
				return total, io.ErrNoProgress
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return total, nil
			}
			return total, readErr
		}
	}
}

func writeFull(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(p) {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

func validateTarget(target string) (string, error) {
	if target == "" || strings.IndexByte(target, 0) >= 0 {
		return "", errors.New("atomicfs: empty or invalid target path")
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if err := rejectSymlinkParents(filepath.Dir(abs)); err != nil {
		return "", err
	}
	info, err := os.Lstat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return abs, nil
	}
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: %s", ErrSymlink, abs)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %s", ErrSpecialFile, abs)
	}
	return abs, nil
}

func rejectSymlinkParents(parent string) error {
	for current := parent; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) {
			next := filepath.Dir(current)
			if next == current {
				return fmt.Errorf("inspect parent %q: %w", current, err)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect parent %q: %w", current, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: parent %s", ErrSymlink, current)
		}
		if !info.IsDir() {
			return fmt.Errorf("atomicfs: parent is not a directory: %s", current)
		}
		next := filepath.Dir(current)
		if next == current {
			break
		}
	}
	return nil
}

func ensureParentDirectories(parent string) ([]string, error) {
	parent = filepath.Clean(parent)
	if err := rejectSymlinkParents(parent); err != nil {
		return nil, err
	}

	var missing []string
	for current := parent; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("%w: parent %s", ErrSymlink, current)
			}
			if !info.IsDir() {
				return nil, fmt.Errorf("atomicfs: parent is not a directory: %s", current)
			}
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		missing = append(missing, current)
		next := filepath.Dir(current)
		if next == current {
			return nil, fmt.Errorf("atomicfs: no existing ancestor for %s", parent)
		}
	}

	created := make([]string, 0, len(missing))
	for i := len(missing) - 1; i >= 0; i-- {
		directory := missing[i]
		if err := rejectSymlinkParents(filepath.Dir(directory)); err != nil {
			return created, err
		}
		// Directories created while installing user data must not make private
		// paths traversable by other local users. Existing directories retain
		// their current permissions.
		err := os.Mkdir(directory, 0o700)
		if errors.Is(err, fs.ErrExist) {
			info, statErr := os.Lstat(directory)
			if statErr != nil {
				return created, statErr
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return created, fmt.Errorf("%w: parent %s", ErrSymlink, directory)
			}
			if !info.IsDir() {
				return created, fmt.Errorf("atomicfs: parent is not a directory: %s", directory)
			}
			continue
		}
		if err != nil {
			return created, err
		}
		created = append(created, directory)
		info, err := os.Lstat(directory)
		if err != nil {
			return created, err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return created, fmt.Errorf("atomicfs: unsafe directory created at %s", directory)
		}
	}
	return created, nil
}

func removeEmptyDirectories(directories []string) error {
	sort.Slice(directories, func(i, j int) bool {
		if len(directories[i]) != len(directories[j]) {
			return len(directories[i]) > len(directories[j])
		}
		return directories[i] > directories[j]
	})
	var removeErrors []error
	for _, directory := range directories {
		if err := os.Remove(directory); err != nil && !errors.Is(err, fs.ErrNotExist) {
			removeErrors = append(removeErrors, fmt.Errorf("remove created directory %q: %w", directory, err))
		}
	}
	return errors.Join(removeErrors...)
}

func sameFileSnapshot(left, right fs.FileInfo) bool {
	return os.SameFile(left, right) &&
		left.Size() == right.Size() &&
		left.Mode() == right.Mode() &&
		left.ModTime().Equal(right.ModTime())
}

func targetKey(abs string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(abs)
	}
	return abs
}

// Hooks are variables solely so same-package tests can force an apply failure
// and exercise rollback. Rollback itself calls replaceFile directly.
var (
	commitReplace     = replaceFile
	commitRemove      = os.Remove
	inspectBeforeRead = func(string) {}
)
