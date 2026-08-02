package atomicfs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.tyss.io/cj3636/dman/internal/plan"
)

func TestBatchCreateUpdateDeleteAndGuard(t *testing.T) {
	dir := t.TempDir()
	createPath := filepath.Join(dir, "create.txt")
	updatePath := filepath.Join(dir, "update.txt")
	deletePath := filepath.Join(dir, "delete.txt")
	guardPath := filepath.Join(dir, "guard.txt")
	absentGuardPath := filepath.Join(dir, "still-absent.txt")

	updateBefore := writeFileState(t, updatePath, []byte("old update"), 0o640)
	deleteBefore := writeFileState(t, deletePath, []byte("old delete"), 0o600)
	guardBefore := writeFileState(t, guardPath, []byte("guarded"), 0o644)
	createData := []byte("created")
	updateData := []byte("new update")
	createState := stateFor(createData, 0o640)
	updateState := stateFor(updateData, 0o600)

	batch := NewBatch()
	t.Cleanup(func() { _ = batch.Close() })
	if err := batch.Guard(guardPath, guardBefore); err != nil {
		t.Fatalf("guard existing: %v", err)
	}
	if err := batch.Guard(absentGuardPath, nil); err != nil {
		t.Fatalf("guard absent: %v", err)
	}
	if err := batch.Write(context.Background(), createPath, nil, createState, bytes.NewReader(createData)); err != nil {
		t.Fatalf("stage create: %v", err)
	}
	if err := batch.Write(context.Background(), updatePath, updateBefore, updateState, bytes.NewReader(updateData)); err != nil {
		t.Fatalf("stage update: %v", err)
	}
	if err := batch.Delete(deletePath, deleteBefore); err != nil {
		t.Fatalf("stage delete: %v", err)
	}
	if err := batch.Commit(context.Background()); err != nil {
		t.Fatalf("commit: %v", err)
	}

	createExpected := createState
	createExpected.Mode = safeCreateMode(createState.Mode)
	mustVerify(t, createPath, &createExpected)
	mustVerify(t, updatePath, &updateState)
	mustVerify(t, deletePath, nil)
	mustVerify(t, guardPath, guardBefore)
	mustVerify(t, absentGuardPath, nil)
	assertNoArtifacts(t, dir)
	if err := batch.Close(); err != nil {
		t.Fatalf("idempotent close: %v", err)
	}
}

func TestWriteRejectsSizeAndHashMismatchWithoutMutation(t *testing.T) {
	for _, test := range []struct {
		name    string
		desired plan.FileState
	}{
		{name: "size", desired: stateFor([]byte("payload-extra"), 0o600)},
		{name: "hash", desired: plan.FileState{Size: 7, SHA256: strings.Repeat("0", 64), Mode: 0o600}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "target.txt")
			before := writeFileState(t, target, []byte("original"), 0o640)
			batch := NewBatch()
			err := batch.Write(context.Background(), target, before, test.desired, bytes.NewReader([]byte("payload")))
			if !errors.Is(err, ErrContentMismatch) {
				t.Fatalf("expected content mismatch, got %v", err)
			}
			mustVerify(t, target, before)
			assertNoArtifacts(t, dir)
			if err := batch.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}
		})
	}
}

func TestWriteReaderAndContextInterruptionDoNotMutate(t *testing.T) {
	t.Run("reader error", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "target.txt")
		before := writeFileState(t, target, []byte("original"), 0o600)
		data := []byte("replacement")
		desired := stateFor(data, 0o600)
		injected := errors.New("reader interrupted")
		batch := NewBatch()
		err := batch.Write(context.Background(), target, before, desired, &errorAfterReader{
			data: data[:4],
			err:  injected,
		})
		if !errors.Is(err, injected) {
			t.Fatalf("expected reader error, got %v", err)
		}
		mustVerify(t, target, before)
		assertNoArtifacts(t, dir)
	})

	t.Run("context cancellation", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "target.txt")
		before := writeFileState(t, target, []byte("original"), 0o600)
		data := []byte("replacement")
		desired := stateFor(data, 0o600)
		ctx, cancel := context.WithCancel(context.Background())
		batch := NewBatch()
		err := batch.Write(ctx, target, before, desired, &cancelingReader{
			data:   data,
			cancel: cancel,
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
		mustVerify(t, target, before)
		assertNoArtifacts(t, dir)
	})
}

func TestCommitStalePreconditionChangesNothing(t *testing.T) {
	dir := t.TempDir()
	firstPath := filepath.Join(dir, "a.txt")
	stalePath := filepath.Join(dir, "b.txt")
	firstBefore := writeFileState(t, firstPath, []byte("first old"), 0o600)
	staleBefore := writeFileState(t, stalePath, []byte("second old"), 0o600)
	firstData := []byte("first new")
	staleData := []byte("second new")
	firstDesired := stateFor(firstData, 0o600)
	staleDesired := stateFor(staleData, 0o600)

	batch := NewBatch()
	if err := batch.Write(context.Background(), firstPath, firstBefore, firstDesired, bytes.NewReader(firstData)); err != nil {
		t.Fatal(err)
	}
	if err := batch.Write(context.Background(), stalePath, staleBefore, staleDesired, bytes.NewReader(staleData)); err != nil {
		t.Fatal(err)
	}
	outsideData := []byte("outside mutation")
	if err := os.WriteFile(stalePath, outsideData, 0o600); err != nil {
		t.Fatal(err)
	}

	err := batch.Commit(context.Background())
	if !errors.Is(err, ErrPreconditionFailed) {
		t.Fatalf("expected stale precondition, got %v", err)
	}
	mustVerify(t, firstPath, firstBefore)
	outsideState := stateFor(outsideData, staleBefore.Mode)
	mustVerify(t, stalePath, &outsideState)
	assertNoArtifacts(t, dir)
	if err := batch.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}

func TestApplyFailureRollsBackAllTargets(t *testing.T) {
	dir := t.TempDir()
	firstPath := filepath.Join(dir, "a.txt")
	secondPath := filepath.Join(dir, "b.txt")
	firstBefore := writeFileState(t, firstPath, []byte("first old"), 0o640)
	secondBefore := writeFileState(t, secondPath, []byte("second old"), 0o600)
	firstData := []byte("first new")
	secondData := []byte("second new")
	firstDesired := stateFor(firstData, 0o600)
	secondDesired := stateFor(secondData, 0o644)

	batch := NewBatch()
	if err := batch.Write(context.Background(), firstPath, firstBefore, firstDesired, bytes.NewReader(firstData)); err != nil {
		t.Fatal(err)
	}
	if err := batch.Write(context.Background(), secondPath, secondBefore, secondDesired, bytes.NewReader(secondData)); err != nil {
		t.Fatal(err)
	}

	originalReplace := commitReplace
	injected := errors.New("injected replacement failure")
	calls := 0
	commitReplace = func(source, target string) error {
		calls++
		if calls == 2 {
			return injected
		}
		return originalReplace(source, target)
	}
	t.Cleanup(func() { commitReplace = originalReplace })

	err := batch.Commit(context.Background())
	if !errors.Is(err, injected) {
		t.Fatalf("expected injected apply failure, got %v", err)
	}
	mustVerify(t, firstPath, firstBefore)
	mustVerify(t, secondPath, secondBefore)
	assertNoArtifacts(t, dir)
}

func TestFailedRollbackRestoreRetainsRecoveryBackup(t *testing.T) {
	dir := t.TempDir()
	firstPath := filepath.Join(dir, "a.txt")
	secondPath := filepath.Join(dir, "b.txt")
	firstBefore := writeFileState(t, firstPath, []byte("first original"), 0o600)
	secondBefore := writeFileState(t, secondPath, []byte("second original"), 0o600)
	firstData := []byte("first replacement")
	secondData := []byte("second replacement")
	firstDesired := stateFor(firstData, firstBefore.Mode)
	secondDesired := stateFor(secondData, secondBefore.Mode)

	batch := NewBatch()
	if err := batch.Write(context.Background(), firstPath, firstBefore, firstDesired, bytes.NewReader(firstData)); err != nil {
		t.Fatal(err)
	}
	if err := batch.Write(context.Background(), secondPath, secondBefore, secondDesired, bytes.NewReader(secondData)); err != nil {
		t.Fatal(err)
	}

	originalCommitReplace := commitReplace
	applyFailure := errors.New("injected second apply failure")
	applyCalls := 0
	commitReplace = func(source, target string) error {
		applyCalls++
		if applyCalls == 2 {
			return applyFailure
		}
		return originalCommitReplace(source, target)
	}
	originalRollbackReplace := rollbackReplace
	restoreFailure := errors.New("injected restore failure")
	rollbackReplace = func(_, target string) error {
		if target != firstPath {
			t.Fatalf("unexpected rollback target %q", target)
		}
		return restoreFailure
	}
	t.Cleanup(func() {
		commitReplace = originalCommitReplace
		rollbackReplace = originalRollbackReplace
	})

	commitErr := batch.Commit(context.Background())
	if !errors.Is(commitErr, applyFailure) || !errors.Is(commitErr, restoreFailure) {
		t.Fatalf("commit error = %v, want apply and restore failures", commitErr)
	}
	mustVerify(t, firstPath, &firstDesired)
	mustVerify(t, secondPath, secondBefore)

	artifacts := listArtifacts(t, dir)
	if len(artifacts) != 1 || !strings.HasPrefix(artifacts[0], ".dman-backup-") {
		t.Fatalf("artifacts = %v, want one retained recovery backup", artifacts)
	}
	backupPath := filepath.Join(dir, artifacts[0])
	mustVerify(t, backupPath, firstBefore)
	if !strings.Contains(commitErr.Error(), strconv.Quote(backupPath)) {
		t.Fatalf("commit error does not report retained backup %q: %v", backupPath, commitErr)
	}

	// Close may clean ordinary artifacts, but it must never delete the only
	// surviving pre-operation copy after restore failure.
	if err := batch.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	mustVerify(t, backupPath, firstBefore)
}

func TestRollbackDoesNotOverwriteConcurrentTargetChange(t *testing.T) {
	dir := t.TempDir()
	firstPath := filepath.Join(dir, "a.txt")
	secondPath := filepath.Join(dir, "b.txt")
	firstBefore := writeFileState(t, firstPath, []byte("first original"), 0o600)
	secondBefore := writeFileState(t, secondPath, []byte("second original"), 0o600)
	firstData := []byte("first replacement")
	secondData := []byte("second replacement")
	concurrentData := []byte("external concurrent edit")
	firstDesired := stateFor(firstData, firstBefore.Mode)
	secondDesired := stateFor(secondData, secondBefore.Mode)

	batch := NewBatch()
	if err := batch.Write(context.Background(), firstPath, firstBefore, firstDesired, bytes.NewReader(firstData)); err != nil {
		t.Fatal(err)
	}
	if err := batch.Write(context.Background(), secondPath, secondBefore, secondDesired, bytes.NewReader(secondData)); err != nil {
		t.Fatal(err)
	}

	originalCommitReplace := commitReplace
	applyFailure := errors.New("injected second apply failure")
	var mutationErr error
	applyCalls := 0
	commitReplace = func(source, target string) error {
		applyCalls++
		if applyCalls == 2 {
			mutationErr = os.WriteFile(firstPath, concurrentData, os.FileMode(firstBefore.Mode))
			if mutationErr != nil {
				return mutationErr
			}
			return applyFailure
		}
		return originalCommitReplace(source, target)
	}
	t.Cleanup(func() { commitReplace = originalCommitReplace })

	commitErr := batch.Commit(context.Background())
	if mutationErr != nil {
		t.Fatalf("inject concurrent mutation: %v", mutationErr)
	}
	if !errors.Is(commitErr, applyFailure) || !errors.Is(commitErr, ErrPreconditionFailed) {
		t.Fatalf("commit error = %v, want apply and rollback precondition failures", commitErr)
	}
	concurrentState := stateFor(concurrentData, firstBefore.Mode)
	mustVerify(t, firstPath, &concurrentState)
	mustVerify(t, secondPath, secondBefore)

	artifacts := listArtifacts(t, dir)
	if len(artifacts) != 1 || !strings.HasPrefix(artifacts[0], ".dman-backup-") {
		t.Fatalf("artifacts = %v, want one retained recovery backup", artifacts)
	}
	backupPath := filepath.Join(dir, artifacts[0])
	mustVerify(t, backupPath, firstBefore)
	if !strings.Contains(commitErr.Error(), strconv.Quote(firstPath)) ||
		!strings.Contains(commitErr.Error(), strconv.Quote(backupPath)) {
		t.Fatalf("commit error does not report target and recovery paths: %v", commitErr)
	}
	if err := batch.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	mustVerify(t, firstPath, &concurrentState)
	mustVerify(t, backupPath, firstBefore)
}

func TestRollbackAcceptsTargetAlreadyRestoredByConcurrentActor(t *testing.T) {
	dir := t.TempDir()
	firstPath := filepath.Join(dir, "a.txt")
	secondPath := filepath.Join(dir, "b.txt")
	firstOriginal := []byte("first original")
	firstBefore := writeFileState(t, firstPath, firstOriginal, 0o600)
	secondBefore := writeFileState(t, secondPath, []byte("second original"), 0o600)
	firstData := []byte("first replacement")
	secondData := []byte("second replacement")
	firstDesired := stateFor(firstData, firstBefore.Mode)
	secondDesired := stateFor(secondData, secondBefore.Mode)

	batch := NewBatch()
	if err := batch.Write(context.Background(), firstPath, firstBefore, firstDesired, bytes.NewReader(firstData)); err != nil {
		t.Fatal(err)
	}
	if err := batch.Write(context.Background(), secondPath, secondBefore, secondDesired, bytes.NewReader(secondData)); err != nil {
		t.Fatal(err)
	}

	originalCommitReplace := commitReplace
	applyFailure := errors.New("injected second apply failure")
	var restoreErr error
	applyCalls := 0
	commitReplace = func(source, target string) error {
		applyCalls++
		if applyCalls == 2 {
			restoreErr = os.WriteFile(firstPath, firstOriginal, os.FileMode(firstBefore.Mode))
			if restoreErr != nil {
				return restoreErr
			}
			return applyFailure
		}
		return originalCommitReplace(source, target)
	}
	t.Cleanup(func() { commitReplace = originalCommitReplace })

	commitErr := batch.Commit(context.Background())
	if restoreErr != nil {
		t.Fatalf("inject concurrent restore: %v", restoreErr)
	}
	if !errors.Is(commitErr, applyFailure) {
		t.Fatalf("commit error = %v, want apply failure", commitErr)
	}
	if errors.Is(commitErr, ErrPreconditionFailed) || strings.Contains(commitErr.Error(), "recovery backup retained") {
		t.Fatalf("already-restored target was treated as a rollback conflict: %v", commitErr)
	}
	mustVerify(t, firstPath, firstBefore)
	mustVerify(t, secondPath, secondBefore)
	assertNoArtifacts(t, dir)
}

func TestCancellationAfterMutationStartsDoesNotInterruptCommit(t *testing.T) {
	dir := t.TempDir()
	firstPath := filepath.Join(dir, "a.txt")
	secondPath := filepath.Join(dir, "b.txt")
	firstBefore := writeFileState(t, firstPath, []byte("first old"), 0o600)
	secondBefore := writeFileState(t, secondPath, []byte("second old"), 0o600)
	firstData := []byte("first new")
	secondData := []byte("second new")
	firstDesired := stateFor(firstData, 0o600)
	secondDesired := stateFor(secondData, 0o600)

	batch := NewBatch()
	if err := batch.Write(context.Background(), firstPath, firstBefore, firstDesired, bytes.NewReader(firstData)); err != nil {
		t.Fatal(err)
	}
	if err := batch.Write(context.Background(), secondPath, secondBefore, secondDesired, bytes.NewReader(secondData)); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	originalReplace := commitReplace
	calls := 0
	commitReplace = func(source, target string) error {
		calls++
		if calls == 1 {
			cancel()
		}
		return originalReplace(source, target)
	}
	t.Cleanup(func() { commitReplace = originalReplace })

	if err := batch.Commit(ctx); err != nil {
		t.Fatalf("commit after cancellation at commit point: %v", err)
	}
	if calls != 2 {
		t.Fatalf("replace calls = %d, want 2", calls)
	}
	mustVerify(t, firstPath, &firstDesired)
	mustVerify(t, secondPath, &secondDesired)
	assertNoArtifacts(t, dir)
}

func TestCommittedCleanupFailureDoesNotMakeOutcomeAmbiguous(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	before := writeFileState(t, target, []byte("old"), 0o600)
	data := []byte("new")
	desired := stateFor(data, before.Mode)

	batch := NewBatch()
	if err := batch.Write(context.Background(), target, before, desired, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}

	originalRemove := removeArtifact
	injected := errors.New("injected cleanup failure")
	removeArtifact = func(path string) error {
		if strings.HasPrefix(filepath.Base(path), ".dman-backup-") {
			return injected
		}
		return originalRemove(path)
	}
	t.Cleanup(func() { removeArtifact = originalRemove })

	if err := batch.Commit(context.Background()); err != nil {
		t.Fatalf("a verified commit must not become a failure because cleanup failed: %v", err)
	}
	mustVerify(t, target, &desired)
	if err := batch.CleanupError(); !errors.Is(err, injected) {
		t.Fatalf("cleanup error = %v, want injected error", err)
	}
	if artifacts := listArtifacts(t, dir); len(artifacts) != 1 || !strings.HasPrefix(artifacts[0], ".dman-backup-") {
		t.Fatalf("retained artifacts = %v, want one rollback backup", artifacts)
	}

	removeArtifact = originalRemove
	if err := batch.Close(); err != nil {
		t.Fatalf("retry cleanup: %v", err)
	}
	if err := batch.CleanupError(); err != nil {
		t.Fatalf("cleanup error after successful retry: %v", err)
	}
	assertNoArtifacts(t, dir)
}

func TestCommitCancellationBeforeMutationCleansStaging(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "missing-home")
	target := filepath.Join(home, "nested", "file.txt")
	data := []byte("new")
	desired := stateFor(data, 0o600)
	batch := NewBatch()
	if err := batch.Write(context.Background(), target, nil, desired, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := batch.Commit(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled commit, got %v", err)
	}
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled commit left staged directories: %v", err)
	}
	assertNoArtifacts(t, base)
}

func TestCreateUnderMissingParents(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "missing-home")
	target := filepath.Join(home, ".config", "tool", "config.txt")
	data := []byte("nested data")
	desired := stateFor(data, 0o600)

	actual, err := Inspect(context.Background(), target)
	if err != nil {
		t.Fatalf("inspect below missing parents: %v", err)
	}
	if actual != nil {
		t.Fatalf("missing target inspected as %#v", actual)
	}
	guard := NewBatch()
	if err := guard.Guard(filepath.Join(base, "other-missing-home", "file"), nil); err != nil {
		t.Fatalf("guard below missing parent: %v", err)
	}
	if err := guard.Commit(context.Background()); err != nil {
		t.Fatalf("commit absent guard: %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, "other-missing-home")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("guard created parent directories: %v", err)
	}

	batch := NewBatch()
	if err := batch.Write(context.Background(), target, nil, desired, bytes.NewReader(data)); err != nil {
		t.Fatalf("stage nested create: %v", err)
	}
	if err := batch.Commit(context.Background()); err != nil {
		t.Fatalf("commit nested create: %v", err)
	}
	mustVerify(t, target, &desired)
	for _, directory := range []string{home, filepath.Join(home, ".config"), filepath.Join(home, ".config", "tool")} {
		info, err := os.Stat(directory)
		if err != nil || !info.IsDir() {
			t.Fatalf("committed directory %s missing or invalid: %v", directory, err)
		}
	}

	abandonedHome := filepath.Join(base, "abandoned-home")
	abandonedTarget := filepath.Join(abandonedHome, "nested", "file")
	abandoned := NewBatch()
	if err := abandoned.Write(context.Background(), abandonedTarget, nil, desired, bytes.NewReader(data)); err != nil {
		t.Fatalf("stage abandoned nested create: %v", err)
	}
	if err := abandoned.Close(); err != nil {
		t.Fatalf("close abandoned batch: %v", err)
	}
	if _, err := os.Stat(abandonedHome); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("aborted batch left created directories: %v", err)
	}
}

func TestInspectDetectsInPlaceMutation(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	writeFileState(t, target, []byte("aaaaaaaa"), 0o600)

	originalHook := inspectBeforeRead
	mutated := false
	var mutationErr error
	inspectBeforeRead = func(path string) {
		if mutated || path != target {
			return
		}
		mutated = true
		mutationErr = os.WriteFile(path, []byte("bbbbbbbb"), 0o600)
		if mutationErr == nil {
			future := time.Now().Add(2 * time.Hour)
			mutationErr = os.Chtimes(path, future, future)
		}
	}
	t.Cleanup(func() { inspectBeforeRead = originalHook })

	_, err := Inspect(context.Background(), target)
	inspectBeforeRead = originalHook
	if mutationErr != nil {
		t.Skipf("platform did not allow deterministic in-place mutation: %v", mutationErr)
	}
	if err == nil || !strings.Contains(err.Error(), "changed while inspecting") {
		t.Fatalf("expected concurrent mutation error, got %v", err)
	}
}

func TestSymlinkTargetsAndParentsAreRejected(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(dir, "outside.txt")
	writeFileState(t, outside, []byte("outside"), 0o600)
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	batch := NewBatch()
	if err := batch.Guard(link, nil); !errors.Is(err, ErrSymlink) {
		t.Fatalf("expected target symlink rejection, got %v", err)
	}

	realParent := filepath.Join(dir, "real-parent")
	if err := os.Mkdir(realParent, 0o755); err != nil {
		t.Fatal(err)
	}
	linkedParent := filepath.Join(dir, "linked-parent")
	if err := os.Symlink(realParent, linkedParent); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	if err := batch.Guard(filepath.Join(linkedParent, "new.txt"), nil); !errors.Is(err, ErrSymlink) {
		t.Fatalf("expected parent symlink rejection, got %v", err)
	}
}

func TestCloseCleansStagedFilesAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	data := []byte("staged")
	desired := stateFor(data, 0o600)
	batch := NewBatch()
	if err := batch.Write(context.Background(), target, nil, desired, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if artifacts := listArtifacts(t, dir); len(artifacts) != 1 {
		t.Fatalf("expected one staged artifact, got %v", artifacts)
	}
	if err := batch.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := batch.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	assertNoArtifacts(t, dir)
	mustVerify(t, target, nil)
	if err := batch.Guard(filepath.Join(dir, "other"), nil); !errors.Is(err, ErrBatchClosed) {
		t.Fatalf("expected closed error, got %v", err)
	}
}

func TestWriteUsesSafeCreateModeAndPreservesUpdateMode(t *testing.T) {
	dir := t.TempDir()
	for _, test := range []struct {
		name       string
		sourceMode uint32
		wantMode   uint32
	}{
		{name: "writable", sourceMode: 0o666, wantMode: 0o600},
		{name: "read only", sourceMode: 0o444, wantMode: 0o400},
	} {
		t.Run("create "+test.name, func(t *testing.T) {
			target := filepath.Join(dir, "create-"+strings.ReplaceAll(test.name, " ", "-")+".txt")
			data := []byte("created")
			desired := stateFor(data, test.sourceMode)
			batch := NewBatch()
			if err := batch.Write(context.Background(), target, nil, desired, bytes.NewReader(data)); err != nil {
				t.Fatal(err)
			}
			if err := batch.Commit(context.Background()); err != nil {
				t.Fatal(err)
			}
			actual, err := Inspect(context.Background(), target)
			if err != nil {
				t.Fatal(err)
			}
			wantMode := test.wantMode
			if runtime.GOOS == "windows" {
				wantMode = normalizeMode(wantMode)
			}
			if actual.Mode != wantMode {
				t.Fatalf("created mode = %04o, want safe mode %04o", actual.Mode, wantMode)
			}
		})
	}

	target := filepath.Join(dir, "update.txt")
	targetMode := uint32(0o640)
	if runtime.GOOS == "windows" {
		targetMode = 0o444
	}
	before := writeFileState(t, target, []byte("old"), targetMode)
	data := []byte("new")
	desired := stateFor(data, 0o777)
	batch := NewBatch()
	if err := batch.Write(context.Background(), target, before, desired, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if err := batch.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	actual, err := Inspect(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	if actual.Mode != normalizeMode(targetMode) {
		t.Fatalf("updated mode = %04o, want preserved mode %04o", actual.Mode, normalizeMode(targetMode))
	}
	if actual.SHA256 != desired.SHA256 || actual.Size != desired.Size {
		t.Fatalf("updated content state = %#v, want %#v", actual, desired)
	}
}

func TestDuplicateAndInvalidOperationsAreRejected(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	batch := NewBatch()
	if err := batch.Guard(target, nil); err != nil {
		t.Fatal(err)
	}
	if err := batch.Guard(target, nil); !errors.Is(err, ErrDuplicateTarget) {
		t.Fatalf("expected duplicate rejection, got %v", err)
	}
	if err := batch.Delete(filepath.Join(dir, "delete.txt"), nil); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected nil delete state rejection, got %v", err)
	}
	invalid := plan.FileState{Size: 0, SHA256: strings.Repeat("A", 64), Mode: 0o600}
	if err := NewBatch().Guard(filepath.Join(dir, "invalid.txt"), &invalid); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected invalid digest rejection, got %v", err)
	}
	if err := NewBatch().Guard(dir, nil); !errors.Is(err, ErrSpecialFile) {
		t.Fatalf("expected directory rejection, got %v", err)
	}
}

type errorAfterReader struct {
	data []byte
	err  error
	done bool
}

func (r *errorAfterReader) Read(p []byte) (int, error) {
	if !r.done {
		r.done = true
		return copy(p, r.data), nil
	}
	return 0, r.err
}

type cancelingReader struct {
	data   []byte
	cancel context.CancelFunc
	done   bool
}

func (r *cancelingReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	n := copy(p, r.data)
	r.cancel()
	return n, nil
}

func stateFor(data []byte, mode uint32) plan.FileState {
	sum := sha256.Sum256(data)
	return plan.FileState{
		Size:   int64(len(data)),
		SHA256: hex.EncodeToString(sum[:]),
		Mode:   mode,
	}
}

func writeFileState(t *testing.T, path string, data []byte, mode uint32) *plan.FileState {
	t.Helper()
	if err := os.WriteFile(path, data, os.FileMode(mode)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, os.FileMode(mode)); err != nil {
		t.Fatal(err)
	}
	state, err := Inspect(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func mustVerify(t *testing.T, path string, expected *plan.FileState) {
	t.Helper()
	if err := Verify(context.Background(), path, expected); err != nil {
		t.Fatalf("verify %s: %v", path, err)
	}
}

func assertNoArtifacts(t *testing.T, dir string) {
	t.Helper()
	if artifacts := listArtifacts(t, dir); len(artifacts) != 0 {
		t.Fatalf("unexpected transaction artifacts: %v", artifacts)
	}
}

func listArtifacts(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var artifacts []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".dman-stage-") || strings.HasPrefix(entry.Name(), ".dman-backup-") {
			artifacts = append(artifacts, entry.Name())
		}
	}
	return artifacts
}
