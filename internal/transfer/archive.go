package transfer

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"time"

	"git.tyss.io/cj3636/dman/internal/plan"
)

const (
	ArchiveContentType = "application/vnd.dman.plan+tar"
	// MaxCanonicalFileSize is the largest size representable by the canonical
	// USTAR format without hidden PAX extension records.
	MaxCanonicalFileSize = int64(0o77777777777)
	// MinCanonicalOperationSize is the smallest possible manifest, empty-file
	// entry, padding, and terminator envelope.
	MinCanonicalOperationSize = int64(5 * 512)
	manifestName              = ".dman/plan.json"
	maxManifestSize           = 4 << 20
	tarBlockSize              = int64(512)
	tarEndSize                = int64(1024)
)

var archiveEpoch = time.Unix(0, 0).UTC()

type OpenSource func(plan.Action) (io.ReadCloser, error)
type BeginArchive func(plan.Plan) error
type ConsumeFile func(index int, action plan.Action, content io.Reader) error

// WriteArchive serializes one canonical plan followed by the exact bytes for
// each create/update action. The encoded manifest is frozen before any source
// is opened, and execution uses that frozen copy rather than caller-owned plan
// slices or state pointers.
func WriteArchive(ctx context.Context, w io.Writer, operation plan.Plan, maxSize int64, open OpenSource) error {
	if err := contextErr(ctx); err != nil {
		return err
	}
	if w == nil {
		return errors.New("archive writer is nil")
	}
	if err := validateArchiveLimit(maxSize); err != nil {
		return err
	}

	frozen, manifest, err := freezePlan(operation)
	if err != nil {
		return err
	}
	archiveSize, err := archiveSize(frozen, int64(len(manifest)))
	if err != nil {
		return err
	}
	if archiveSize > maxSize {
		return fmt.Errorf("archive size %d exceeds operation limit %d", archiveSize, maxSize)
	}
	if hasTransfers(frozen) && open == nil {
		return errors.New("archive source opener is nil")
	}
	if err := contextErr(ctx); err != nil {
		return err
	}

	counter := &countingWriter{w: &contextWriter{ctx: ctx, w: w}}
	tw := tar.NewWriter(counter)
	if err := writeHeader(tw, manifestName, int64(len(manifest)), 0o600); err != nil {
		return err
	}
	if _, err := tw.Write(manifest); err != nil {
		return fmt.Errorf("write plan manifest: %w", err)
	}

	for index, action := range frozen.Actions {
		state := transferState(frozen.Direction, action)
		if state == nil {
			continue
		}
		if err := contextErr(ctx); err != nil {
			return err
		}

		rc, err := open(detachAction(action))
		if err != nil {
			return fmt.Errorf("open source %s:%s: %w", action.User, action.Path, err)
		}
		if rc == nil {
			return fmt.Errorf("open source %s:%s: nil reader", action.User, action.Path)
		}
		name := entryName(index)
		if err := writeHeader(tw, name, state.Size, int64(state.Mode)); err != nil {
			closeErr := rc.Close()
			if closeErr != nil {
				return errors.Join(err, fmt.Errorf("close source %s:%s: %w", action.User, action.Path, closeErr))
			}
			return err
		}
		copyErr := copyAndVerify(ctx, tw, rc, *state)
		closeErr := rc.Close()
		if copyErr != nil {
			copyErr = fmt.Errorf("read source %s:%s: %w", action.User, action.Path, copyErr)
		}
		if closeErr != nil {
			closeErr = fmt.Errorf("close source %s:%s: %w", action.User, action.Path, closeErr)
		}
		if err := errors.Join(copyErr, closeErr); err != nil {
			return err
		}
	}
	if err := contextErr(ctx); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("close archive: %w", err)
	}
	if counter.n != archiveSize {
		return fmt.Errorf("archive encoder wrote %d bytes, expected %d", counter.n, archiveSize)
	}
	return nil
}

// ReadArchive validates a complete, canonical archive and supplies each
// planned file in plan order. Callbacks receive detached plan values, so they
// cannot change the envelope that this function continues to enforce.
// Consumers should stage their writes and commit only after ReadArchive
// succeeds, because a later entry can still make a streaming archive invalid.
func ReadArchive(ctx context.Context, r io.Reader, maxSize int64, begin BeginArchive, consume ConsumeFile) (plan.Plan, error) {
	if err := contextErr(ctx); err != nil {
		return plan.Plan{}, err
	}
	if r == nil {
		return plan.Plan{}, errors.New("archive reader is nil")
	}
	if err := validateArchiveLimit(maxSize); err != nil {
		return plan.Plan{}, err
	}

	bounded := &io.LimitedReader{R: &contextReader{ctx: ctx, r: r}, N: maxSize + 1}
	counter := &countingReader{r: bounded}
	tr := tar.NewReader(counter)
	header, err := tr.Next()
	if err != nil {
		return plan.Plan{}, fmt.Errorf("read plan manifest header: %w", err)
	}
	if header.Size <= 0 || header.Size > maxManifestSize {
		return plan.Plan{}, fmt.Errorf("invalid plan manifest size %d", header.Size)
	}
	if err := validateHeader(header, manifestName, header.Size, 0o600); err != nil {
		return plan.Plan{}, err
	}
	manifest := make([]byte, int(header.Size))
	if _, err := io.ReadFull(&contextReader{ctx: ctx, r: tr}, manifest); err != nil {
		return plan.Plan{}, fmt.Errorf("read plan manifest: %w", err)
	}

	var operation plan.Plan
	if err := decodeJSON(bytes.NewReader(manifest), &operation); err != nil {
		return plan.Plan{}, fmt.Errorf("decode plan manifest: %w", err)
	}
	if err := operation.Validate(); err != nil {
		return plan.Plan{}, fmt.Errorf("invalid plan manifest: %w", err)
	}
	canonical, err := marshalPlan(operation)
	if err != nil {
		return plan.Plan{}, err
	}
	if !bytes.Equal(manifest, canonical) {
		return plan.Plan{}, errors.New("plan manifest is not in canonical encoding")
	}
	wantManifestHeader, err := canonicalHeader(manifestName, int64(len(canonical)), 0o600)
	if err != nil {
		return plan.Plan{}, err
	}
	if !bytes.Equal(counter.initialHeader, wantManifestHeader) {
		return plan.Plan{}, errors.New("plan manifest header is not in canonical encoding")
	}
	expectedSize, err := archiveSize(operation, int64(len(canonical)))
	if err != nil {
		return plan.Plan{}, err
	}
	if expectedSize > maxSize {
		return plan.Plan{}, fmt.Errorf("archive size %d exceeds operation limit %d", expectedSize, maxSize)
	}
	if hasTransfers(operation) && consume == nil {
		return plan.Plan{}, errors.New("archive file consumer is nil")
	}
	if err := contextErr(ctx); err != nil {
		return plan.Plan{}, err
	}
	if begin != nil {
		if err := begin(detachPlan(operation)); err != nil {
			return plan.Plan{}, fmt.Errorf("begin archive: %w", err)
		}
	}

	previousSize := int64(len(canonical))
	for index, action := range operation.Actions {
		state := transferState(operation.Direction, action)
		if state == nil {
			continue
		}
		if err := contextErr(ctx); err != nil {
			return plan.Plan{}, err
		}
		wantHeader, err := canonicalHeader(entryName(index), state.Size, int64(state.Mode))
		if err != nil {
			return plan.Plan{}, err
		}
		if err := counter.expect(canonicalTransition(previousSize, wantHeader)); err != nil {
			return plan.Plan{}, err
		}
		header, err = tr.Next()
		if err != nil {
			return plan.Plan{}, fmt.Errorf("read archive entry %d for %s:%s: %w", index, action.User, action.Path, err)
		}
		if err := counter.expectationError(); err != nil {
			return plan.Plan{}, err
		}
		if err := validateHeader(header, entryName(index), state.Size, int64(state.Mode)); err != nil {
			return plan.Plan{}, err
		}

		hash := sha256.New()
		entry := &io.LimitedReader{R: &contextReader{ctx: ctx, r: tr}, N: state.Size}
		if err := consume(index, detachAction(action), io.TeeReader(entry, hash)); err != nil {
			return plan.Plan{}, fmt.Errorf("consume %s:%s: %w", action.User, action.Path, err)
		}
		if entry.N != 0 {
			return plan.Plan{}, fmt.Errorf("consumer left %d unread bytes for %s:%s", entry.N, action.User, action.Path)
		}
		if got := hex.EncodeToString(hash.Sum(nil)); got != state.SHA256 {
			return plan.Plan{}, fmt.Errorf("archive hash mismatch for %s:%s: got %s, want %s", action.User, action.Path, got, state.SHA256)
		}
		previousSize = state.Size
	}
	if err := counter.expect(canonicalTransition(previousSize, make([]byte, tarEndSize))); err != nil {
		return plan.Plan{}, err
	}
	if header, err = tr.Next(); err != io.EOF {
		if err == nil {
			return plan.Plan{}, fmt.Errorf("unexpected extra archive entry %q", header.Name)
		}
		return plan.Plan{}, fmt.Errorf("finish archive: %w", err)
	}
	if err := counter.expectationError(); err != nil {
		return plan.Plan{}, err
	}
	if counter.n != expectedSize {
		if counter.n < expectedSize {
			return plan.Plan{}, fmt.Errorf("truncated archive: read %d bytes, expected %d", counter.n, expectedSize)
		}
		return plan.Plan{}, fmt.Errorf("non-canonical archive size: read %d bytes, expected %d", counter.n, expectedSize)
	}
	var extra [1]byte
	n, readErr := counter.Read(extra[:])
	if n != 0 {
		return plan.Plan{}, errors.New("unexpected trailing data after archive terminator")
	}
	if readErr == nil {
		return plan.Plan{}, errors.New("archive reader returned no data without EOF")
	}
	if !errors.Is(readErr, io.EOF) {
		return plan.Plan{}, fmt.Errorf("check archive terminator: %w", readErr)
	}
	if err := contextErr(ctx); err != nil {
		return plan.Plan{}, err
	}
	return operation, nil
}

// ArchiveSize returns the exact byte length of the canonical USTAR envelope
// that WriteArchive will emit for operation.
func ArchiveSize(operation plan.Plan) (int64, error) {
	manifest, err := marshalPlan(operation)
	if err != nil {
		return 0, err
	}
	return archiveSize(operation, int64(len(manifest)))
}

func archiveSize(operation plan.Plan, manifestSize int64) (int64, error) {
	if manifestSize <= 0 || manifestSize > maxManifestSize {
		return 0, fmt.Errorf("invalid plan manifest size %d", manifestSize)
	}
	total, err := tarEntrySize(manifestSize)
	if err != nil {
		return 0, fmt.Errorf("plan manifest: %w", err)
	}
	for _, action := range operation.Actions {
		state := transferState(operation.Direction, action)
		if state == nil {
			continue
		}
		entrySize, err := tarEntrySize(state.Size)
		if err != nil {
			return 0, fmt.Errorf("file %s:%s: %w", action.User, action.Path, err)
		}
		total, err = checkedAdd(total, entrySize)
		if err != nil {
			return 0, fmt.Errorf("archive size: %w", err)
		}
	}
	return checkedAdd(total, tarEndSize)
}

func tarEntrySize(size int64) (int64, error) {
	if size < 0 {
		return 0, errors.New("negative file size")
	}
	if size > MaxCanonicalFileSize {
		return 0, fmt.Errorf("file size %d exceeds canonical archive limit %d", size, MaxCanonicalFileSize)
	}
	padded := size
	if remainder := size % tarBlockSize; remainder != 0 {
		padded += tarBlockSize - remainder
	}
	return checkedAdd(tarBlockSize, padded)
}

func checkedAdd(left, right int64) (int64, error) {
	if left < 0 || right < 0 || left > math.MaxInt64-right {
		return 0, errors.New("size exceeds int64")
	}
	return left + right, nil
}

func validateArchiveLimit(maxSize int64) error {
	if maxSize <= 0 {
		return errors.New("archive size limit must be positive")
	}
	if maxSize == math.MaxInt64 {
		return errors.New("archive size limit must be less than the maximum int64 value")
	}
	return nil
}

func transferState(direction plan.Direction, action plan.Action) *plan.FileState {
	if action.Kind != plan.Create && action.Kind != plan.Update {
		return nil
	}
	if direction == plan.Publish {
		return action.Local
	}
	return action.Remote
}

func hasTransfers(operation plan.Plan) bool {
	for _, action := range operation.Actions {
		if transferState(operation.Direction, action) != nil {
			return true
		}
	}
	return false
}

func entryName(index int) string { return fmt.Sprintf(".dman/files/%06d", index) }

func writeHeader(tw *tar.Writer, name string, size, mode int64) error {
	header := &tar.Header{
		Name:     name,
		Mode:     mode,
		Size:     size,
		Typeflag: tar.TypeReg,
		ModTime:  archiveEpoch,
		Format:   tar.FormatUSTAR,
	}
	if err := tw.WriteHeader(header); err != nil {
		return fmt.Errorf("write archive header %q: %w", name, err)
	}
	return nil
}

func canonicalHeader(name string, size, mode int64) ([]byte, error) {
	var encoded bytes.Buffer
	tw := tar.NewWriter(&encoded)
	if err := writeHeader(tw, name, size, mode); err != nil {
		return nil, err
	}
	if encoded.Len() != int(tarBlockSize) {
		return nil, fmt.Errorf("canonical header %q encoded to %d bytes", name, encoded.Len())
	}
	return encoded.Bytes(), nil
}

func canonicalTransition(previousSize int64, following []byte) []byte {
	padding := (tarBlockSize - previousSize%tarBlockSize) % tarBlockSize
	transition := make([]byte, int(padding)+len(following))
	copy(transition[int(padding):], following)
	return transition
}

func validateHeader(header *tar.Header, wantName string, wantSize, wantMode int64) error {
	if header == nil {
		return errors.New("archive contains a nil header")
	}
	if header.Name != wantName || path.Clean(header.Name) != header.Name {
		return fmt.Errorf("unexpected archive entry %q, want %q", header.Name, wantName)
	}
	if header.Format != tar.FormatUSTAR {
		return fmt.Errorf("archive entry %q uses non-canonical format %v", header.Name, header.Format)
	}
	if header.Typeflag != tar.TypeReg {
		return fmt.Errorf("archive entry %q is not a canonical regular file", header.Name)
	}
	if header.Size != wantSize {
		return fmt.Errorf("archive entry %q size %d does not match planned size %d", header.Name, header.Size, wantSize)
	}
	if header.Mode != wantMode {
		return fmt.Errorf("archive entry %q mode %#o does not match planned mode %#o", header.Name, header.Mode, wantMode)
	}
	if header.Linkname != "" || header.Uid != 0 || header.Gid != 0 || header.Uname != "" || header.Gname != "" || header.Devmajor != 0 || header.Devminor != 0 {
		return fmt.Errorf("archive entry %q contains unexpected ownership, device, or link metadata", header.Name)
	}
	if !header.ModTime.Equal(archiveEpoch) || !header.AccessTime.IsZero() || !header.ChangeTime.IsZero() {
		return fmt.Errorf("archive entry %q contains non-canonical timestamps", header.Name)
	}
	if len(header.PAXRecords) != 0 {
		return fmt.Errorf("archive entry %q contains extended metadata", header.Name)
	}
	return nil
}

func freezePlan(operation plan.Plan) (plan.Plan, []byte, error) {
	manifest, err := marshalPlan(operation)
	if err != nil {
		return plan.Plan{}, nil, err
	}
	var frozen plan.Plan
	if err := json.Unmarshal(manifest, &frozen); err != nil {
		return plan.Plan{}, nil, fmt.Errorf("freeze plan: %w", err)
	}
	return frozen, manifest, nil
}

func marshalPlan(operation plan.Plan) ([]byte, error) {
	if err := operation.Validate(); err != nil {
		return nil, fmt.Errorf("invalid plan: %w", err)
	}
	manifest, err := json.Marshal(operation)
	if err != nil {
		return nil, fmt.Errorf("encode plan: %w", err)
	}
	manifest = append(manifest, '\n')
	if len(manifest) > maxManifestSize {
		return nil, fmt.Errorf("plan manifest exceeds %d bytes", maxManifestSize)
	}
	return manifest, nil
}

func detachPlan(operation plan.Plan) plan.Plan {
	copy := operation
	copy.Actions = make([]plan.Action, len(operation.Actions))
	for index, action := range operation.Actions {
		copy.Actions[index] = detachAction(action)
	}
	return copy
}

func detachAction(action plan.Action) plan.Action {
	copy := action
	if action.Local != nil {
		state := *action.Local
		copy.Local = &state
	}
	if action.Remote != nil {
		state := *action.Remote
		copy.Remote = &state
	}
	return copy
}

func copyAndVerify(ctx context.Context, dst io.Writer, src io.Reader, state plan.FileState) error {
	hash := sha256.New()
	reader := &contextReader{ctx: ctx, r: src}
	written, err := io.CopyN(io.MultiWriter(dst, hash), reader, state.Size)
	if err != nil {
		return fmt.Errorf("copy %d of %d bytes: %w", written, state.Size, err)
	}
	var extra [1]byte
	n, err := reader.Read(extra[:])
	if n != 0 {
		return errors.New("source grew after planning")
	}
	if err == nil {
		return errors.New("source returned no data without EOF while checking its planned size")
	}
	if !errors.Is(err, io.EOF) {
		return fmt.Errorf("check source length: %w", err)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != state.SHA256 {
		return fmt.Errorf("source hash mismatch: got %s, want %s", got, state.SHA256)
	}
	return contextErr(ctx)
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := contextErr(r.ctx); err != nil {
		return 0, err
	}
	n, err := r.r.Read(p)
	if contextErr := contextErr(r.ctx); contextErr != nil {
		if n > 0 {
			return n, contextErr
		}
		return 0, contextErr
	}
	return n, err
}

type contextWriter struct {
	ctx context.Context
	w   io.Writer
}

func (w *contextWriter) Write(p []byte) (int, error) {
	if err := contextErr(w.ctx); err != nil {
		return 0, err
	}
	n, err := w.w.Write(p)
	if contextErr := contextErr(w.ctx); contextErr != nil {
		if n > 0 {
			return n, contextErr
		}
		return 0, contextErr
	}
	return n, err
}

type countingReader struct {
	r             io.Reader
	n             int64
	initialHeader []byte
	expected      []byte
	validationErr error
}

func (r *countingReader) Read(p []byte) (int, error) {
	if r.validationErr != nil {
		return 0, r.validationErr
	}
	n, err := r.r.Read(p)
	r.n += int64(n)
	if remaining := int(tarBlockSize) - len(r.initialHeader); remaining > 0 && n > 0 {
		captured := n
		if captured > remaining {
			captured = remaining
		}
		r.initialHeader = append(r.initialHeader, p[:captured]...)
	}
	if len(r.expected) > 0 && n > 0 {
		checked := n
		if checked > len(r.expected) {
			checked = len(r.expected)
		}
		if !bytes.Equal(p[:checked], r.expected[:checked]) {
			r.validationErr = errors.New("archive contains non-canonical header, padding, or terminator bytes")
			return 0, r.validationErr
		}
		r.expected = r.expected[checked:]
	}
	return n, err
}

func (r *countingReader) expect(expected []byte) error {
	if r.validationErr != nil {
		return r.validationErr
	}
	if len(r.expected) != 0 {
		return fmt.Errorf("archive parser has %d unchecked transition bytes", len(r.expected))
	}
	r.expected = append(r.expected[:0], expected...)
	return nil
}

func (r *countingReader) expectationError() error {
	if r.validationErr != nil {
		return r.validationErr
	}
	if len(r.expected) != 0 {
		return fmt.Errorf("archive transition is truncated by %d bytes", len(r.expected))
	}
	return nil
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (w *countingWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.n += int64(n)
	return n, err
}

func contextErr(ctx context.Context) error {
	if ctx == nil {
		return errors.New("context is nil")
	}
	return ctx.Err()
}
