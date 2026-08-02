package transfer

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"git.tyss.io/cj3636/dman/internal/plan"
)

func TestArchiveRoundTripUsesExactPlan(t *testing.T) {
	operation := testPublishPlan(t, "hello")
	var archive bytes.Buffer
	if err := WriteArchive(context.Background(), &archive, operation, 1<<20, func(action plan.Action) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("hello")), nil
	}); err != nil {
		t.Fatal(err)
	}

	var begun plan.Plan
	var content string
	decoded, err := ReadArchive(context.Background(), bytes.NewReader(archive.Bytes()), 1<<20,
		func(got plan.Plan) error {
			begun = got
			return nil
		},
		func(_ int, _ plan.Action, reader io.Reader) error {
			body, err := io.ReadAll(reader)
			content = string(body)
			return err
		})
	if err != nil {
		t.Fatal(err)
	}
	if decoded.ID != operation.ID || begun.ID != operation.ID {
		t.Fatalf("plan IDs = %q/%q, want %q", decoded.ID, begun.ID, operation.ID)
	}
	if content != "hello" {
		t.Fatalf("content = %q", content)
	}
}

func TestWriteArchiveRejectsChangedSource(t *testing.T) {
	operation := testPublishPlan(t, "hello")
	for _, source := range []string{"hell", "hello!", "jello"} {
		t.Run(source, func(t *testing.T) {
			var archive bytes.Buffer
			err := WriteArchive(context.Background(), &archive, operation, 1<<20, func(plan.Action) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader(source)), nil
			})
			if err == nil {
				t.Fatal("expected changed source to fail")
			}
		})
	}
}

func TestReadArchiveRejectsPartialAndTamperedData(t *testing.T) {
	operation := testPublishPlan(t, "hello")
	var archive bytes.Buffer
	if err := WriteArchive(context.Background(), &archive, operation, 1<<20, func(plan.Action) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("hello")), nil
	}); err != nil {
		t.Fatal(err)
	}
	original := archive.Bytes()

	t.Run("partial", func(t *testing.T) {
		_, err := ReadArchive(context.Background(), bytes.NewReader(original[:len(original)-700]), 1<<20, nil,
			func(_ int, _ plan.Action, reader io.Reader) error { _, err := io.Copy(io.Discard, reader); return err })
		if err == nil {
			t.Fatal("expected partial archive to fail")
		}
	})

	t.Run("payload hash", func(t *testing.T) {
		tampered := append([]byte(nil), original...)
		index := bytes.LastIndex(tampered, []byte("hello"))
		if index < 0 {
			t.Fatal("payload not found")
		}
		tampered[index] = 'j'
		_, err := ReadArchive(context.Background(), bytes.NewReader(tampered), 1<<20, nil,
			func(_ int, _ plan.Action, reader io.Reader) error { _, err := io.Copy(io.Discard, reader); return err })
		if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestReadArchiveRequiresConsumerToConsumeEntry(t *testing.T) {
	operation := testPublishPlan(t, "hello")
	var archive bytes.Buffer
	if err := WriteArchive(context.Background(), &archive, operation, 1<<20, func(plan.Action) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("hello")), nil
	}); err != nil {
		t.Fatal(err)
	}
	_, err := ReadArchive(context.Background(), bytes.NewReader(archive.Bytes()), 1<<20, nil,
		func(_ int, _ plan.Action, _ io.Reader) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "unread bytes") {
		t.Fatalf("error = %v", err)
	}
}

func TestArchiveIsDeterministicAndExactlySized(t *testing.T) {
	operation, contents := testMixedPublishPlan(t)
	first := writeTestArchive(t, operation, contents, 1<<20)
	second := writeTestArchive(t, operation, contents, 1<<20)
	if !bytes.Equal(first, second) {
		t.Fatal("identical plans and sources produced different archives")
	}

	size, err := ArchiveSize(operation)
	if err != nil {
		t.Fatal(err)
	}
	if size != int64(len(first)) {
		t.Fatalf("ArchiveSize = %d, encoded length = %d", size, len(first))
	}

	var exact bytes.Buffer
	if err := WriteArchive(context.Background(), &exact, operation, size, sourceMap(contents)); err != nil {
		t.Fatalf("exact archive limit failed: %v", err)
	}
	opened := false
	var tooSmall bytes.Buffer
	err = WriteArchive(context.Background(), &tooSmall, operation, size-1, func(action plan.Action) (io.ReadCloser, error) {
		opened = true
		return sourceMap(contents)(action)
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds operation limit") {
		t.Fatalf("too-small limit error = %v", err)
	}
	if opened {
		t.Fatal("source was opened after archive preflight failed")
	}

	if _, err := ReadArchive(context.Background(), bytes.NewReader(first), size, nil, consumeAll); err != nil {
		t.Fatalf("exact read limit failed: %v", err)
	}
	if _, err := ReadArchive(context.Background(), bytes.NewReader(first), size-1, nil, consumeAll); err == nil {
		t.Fatal("ReadArchive accepted an archive over its exact limit")
	}
}

func TestArchiveEntryNamesUseCanonicalPlanIndexes(t *testing.T) {
	operation, contents := testMixedPublishPlan(t)
	encoded := writeTestArchive(t, operation, contents, 1<<20)
	reader := tar.NewReader(bytes.NewReader(encoded))
	header, err := reader.Next()
	if err != nil || header.Name != manifestName {
		t.Fatalf("manifest header = %#v, %v", header, err)
	}
	if _, err := io.Copy(io.Discard, reader); err != nil {
		t.Fatal(err)
	}
	var names []string
	for {
		header, err = reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, header.Name)
		if _, err := io.Copy(io.Discard, reader); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := strings.Join(names, ","), ".dman/files/000000,.dman/files/000002"; got != want {
		t.Fatalf("entry names = %q, want %q", got, want)
	}
}

func TestReadArchiveRejectsNonCanonicalBytes(t *testing.T) {
	operation := testPublishPlan(t, "hello")
	contents := map[string]string{".bashrc": "hello"}
	canonical := writeTestArchive(t, operation, contents, 1<<20)
	manifest, err := marshalPlan(operation)
	if err != nil {
		t.Fatal(err)
	}
	manifestPadding := int(tarBlockSize) + len(manifest)
	fileHeader := int(tarBlockSize) + paddedLength(len(manifest))
	filePadding := fileHeader + int(tarBlockSize) + len("hello")

	tests := map[string][]byte{}
	paddingTampered := append([]byte(nil), canonical...)
	paddingTampered[manifestPadding] = 1
	tests["manifest padding"] = paddingTampered
	filePaddingTampered := append([]byte(nil), canonical...)
	filePaddingTampered[filePadding] = 1
	tests["file padding"] = filePaddingTampered
	tests["trailing byte"] = append(append([]byte(nil), canonical...), 1)
	tests["extra zero block"] = append(append([]byte(nil), canonical...), make([]byte, tarBlockSize)...)
	tests["missing terminator block"] = append([]byte(nil), canonical[:len(canonical)-int(tarBlockSize)]...)

	for name, encoded := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadArchive(context.Background(), bytes.NewReader(encoded), 1<<20, nil, consumeAll); err == nil {
				t.Fatal("tampered archive succeeded")
			}
		})
	}
}

func TestReadArchiveRejectsNonCanonicalHeadersAndManifest(t *testing.T) {
	operation := testPublishPlan(t, "hello")
	contents := map[string]string{".bashrc": "hello"}
	canonicalManifest, err := marshalPlan(operation)
	if err != nil {
		t.Fatal(err)
	}
	pretty, err := json.MarshalIndent(operation, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	pretty = append(pretty, '\n')

	tests := map[string][]byte{
		"manifest whitespace": customTestArchive(t, operation, contents, pretty, nil, nil, false),
		"manifest ownership": customTestArchive(t, operation, contents, canonicalManifest, nil, func(index int, header *tar.Header) {
			if index == -1 {
				header.Uid = 1
			}
		}, false),
		"file mode": customTestArchive(t, operation, contents, canonicalManifest, nil, func(index int, header *tar.Header) {
			if index >= 0 {
				header.Mode = 0o644
			}
		}, false),
		"PAX metadata": customTestArchive(t, operation, contents, canonicalManifest, nil, func(index int, header *tar.Header) {
			if index == -1 {
				header.Format = tar.FormatPAX
				header.AccessTime = archiveEpoch
			}
		}, false),
	}
	for name, encoded := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadArchive(context.Background(), bytes.NewReader(encoded), 1<<20, nil, consumeAll); err == nil {
				t.Fatal("non-canonical archive succeeded")
			}
		})
	}
}

func TestReadArchiveRejectsMissingReorderedAndExtraEntries(t *testing.T) {
	operation, contents := testMixedPublishPlan(t)
	manifest, err := marshalPlan(operation)
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string][]byte{
		"missing":   customTestArchive(t, operation, contents, manifest, []int{0}, nil, false),
		"reordered": customTestArchive(t, operation, contents, manifest, []int{2, 0}, nil, false),
		"extra":     customTestArchive(t, operation, contents, manifest, []int{0, 2}, nil, true),
	}
	for name, encoded := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadArchive(context.Background(), bytes.NewReader(encoded), 1<<20, nil, consumeAll); err == nil {
				t.Fatal("invalid entry sequence succeeded")
			}
		})
	}
}

func TestArchiveCallbacksCannotMutateEnvelope(t *testing.T) {
	operation := testPublishPlan(t, "hello")
	var encoded bytes.Buffer
	err := WriteArchive(context.Background(), &encoded, operation, 1<<20, func(action plan.Action) (io.ReadCloser, error) {
		action.Path = "changed"
		action.Local.Size = 0
		return io.NopCloser(strings.NewReader("hello")), nil
	})
	if err != nil {
		t.Fatalf("source callback changed writer envelope: %v", err)
	}

	decoded, err := ReadArchive(context.Background(), bytes.NewReader(encoded.Bytes()), 1<<20,
		func(candidate plan.Plan) error {
			candidate.Actions[0].Path = "changed"
			candidate.Actions[0].Local.Size = 0
			return nil
		},
		func(_ int, action plan.Action, reader io.Reader) error {
			if action.Path != ".bashrc" || action.Local.Size != 5 {
				t.Fatalf("consumer received mutated action: %#v", action)
			}
			action.Local.Size = 0
			_, err := io.Copy(io.Discard, reader)
			return err
		})
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Actions[0].Path != ".bashrc" || decoded.Actions[0].Local.Size != 5 {
		t.Fatalf("decoded plan was mutated through a callback: %#v", decoded.Actions[0])
	}
}

func TestArchiveHonorsCancellationAndValidatesCallbacks(t *testing.T) {
	operation := testPublishPlan(t, "hello")
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	opened := false
	err := WriteArchive(canceled, io.Discard, operation, 1<<20, func(plan.Action) (io.ReadCloser, error) {
		opened = true
		return io.NopCloser(strings.NewReader("hello")), nil
	})
	if !errors.Is(err, context.Canceled) || opened {
		t.Fatalf("canceled WriteArchive = %v, opened = %v", err, opened)
	}
	if err := WriteArchive(context.Background(), io.Discard, operation, 1<<20, nil); err == nil {
		t.Fatal("WriteArchive accepted a nil source opener")
	}

	encoded := writeTestArchive(t, operation, map[string]string{".bashrc": "hello"}, 1<<20)
	beginCalled := false
	if _, err := ReadArchive(context.Background(), bytes.NewReader(encoded), 1<<20, func(plan.Plan) error {
		beginCalled = true
		return nil
	}, nil); err == nil {
		t.Fatal("ReadArchive accepted a nil consumer")
	}
	if beginCalled {
		t.Fatal("begin callback ran before callback preflight completed")
	}

	readContext, cancelRead := context.WithCancel(context.Background())
	_, err = ReadArchive(readContext, bytes.NewReader(encoded), 1<<20, nil,
		func(_ int, _ plan.Action, reader io.Reader) error {
			if _, err := io.Copy(io.Discard, reader); err != nil {
				return err
			}
			cancelRead()
			return nil
		})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ReadArchive cancellation error = %v", err)
	}
}

func TestArchiveRejectsFilesOutsideCanonicalUSTARLimit(t *testing.T) {
	state := plan.FileState{Size: MaxCanonicalFileSize + 1, SHA256: strings.Repeat("0", sha256.Size*2), Mode: 0o600}
	operation, err := plan.Build(plan.Publish, false, []plan.Item{{User: "alice", Path: "huge", State: state}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ArchiveSize(operation); err == nil || !strings.Contains(err.Error(), "canonical archive limit") {
		t.Fatalf("ArchiveSize error = %v", err)
	}
}

func testPublishPlan(t *testing.T, content string) plan.Plan {
	t.Helper()
	digest := sha256.Sum256([]byte(content))
	state := plan.FileState{Size: int64(len(content)), SHA256: hex.EncodeToString(digest[:]), Mode: 0o600}
	operation, err := plan.Build(plan.Publish, false,
		[]plan.Item{{User: "alice", Path: ".bashrc", State: state}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return operation
}

func testMixedPublishPlan(t *testing.T) (plan.Plan, map[string]string) {
	t.Helper()
	contents := map[string]string{"a": "one", "b": "same", "c": "three"}
	local := []plan.Item{
		{User: "alice", Path: "c", State: testState("three", 0o640)},
		{User: "alice", Path: "a", State: testState("one", 0o600)},
		{User: "alice", Path: "b", State: testState("same", 0o644)},
	}
	remote := []plan.Item{
		{User: "alice", Path: "c", State: testState("old", 0o600)},
		{User: "alice", Path: "b", State: testState("same", 0o644)},
	}
	operation, err := plan.Build(plan.Publish, false, local, remote)
	if err != nil {
		t.Fatal(err)
	}
	return operation, contents
}

func testState(content string, mode uint32) plan.FileState {
	digest := sha256.Sum256([]byte(content))
	return plan.FileState{Size: int64(len(content)), SHA256: hex.EncodeToString(digest[:]), Mode: mode}
}

func sourceMap(contents map[string]string) OpenSource {
	return func(action plan.Action) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(contents[action.Path])), nil
	}
}

func writeTestArchive(t *testing.T, operation plan.Plan, contents map[string]string, limit int64) []byte {
	t.Helper()
	var encoded bytes.Buffer
	if err := WriteArchive(context.Background(), &encoded, operation, limit, sourceMap(contents)); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

func consumeAll(_ int, _ plan.Action, reader io.Reader) error {
	_, err := io.Copy(io.Discard, reader)
	return err
}

func paddedLength(length int) int {
	block := int(tarBlockSize)
	return (length + block - 1) / block * block
}

func customTestArchive(t *testing.T, operation plan.Plan, contents map[string]string, manifest []byte, order []int, mutate func(int, *tar.Header), extra bool) []byte {
	t.Helper()
	var encoded bytes.Buffer
	tw := tar.NewWriter(&encoded)
	write := func(index int, name string, content []byte, mode int64) {
		header := &tar.Header{Name: name, Mode: mode, Size: int64(len(content)), Typeflag: tar.TypeReg, ModTime: archiveEpoch, Format: tar.FormatUSTAR}
		if mutate != nil {
			mutate(index, header)
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	write(-1, manifestName, manifest, 0o600)
	if order == nil {
		for index, action := range operation.Actions {
			if transferState(operation.Direction, action) != nil {
				order = append(order, index)
			}
		}
	}
	for _, index := range order {
		action := operation.Actions[index]
		state := transferState(operation.Direction, action)
		write(index, entryName(index), []byte(contents[action.Path]), int64(state.Mode))
	}
	if extra {
		write(999999, ".dman/files/999999", []byte("extra"), 0o600)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}
