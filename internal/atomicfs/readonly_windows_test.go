//go:build windows

package atomicfs

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestWindowsReadOnlyUpdateDeleteAndFailureRestore(t *testing.T) {
	t.Run("update and delete", func(t *testing.T) {
		dir := t.TempDir()
		updatePath := filepath.Join(dir, "update.txt")
		deletePath := filepath.Join(dir, "delete.txt")
		updateBefore := writeFileState(t, updatePath, []byte("old update"), 0o444)
		deleteBefore := writeFileState(t, deletePath, []byte("old delete"), 0o444)
		newData := []byte("new update")
		desired := stateFor(newData, 0o444)

		batch := NewBatch()
		if err := batch.Write(context.Background(), updatePath, updateBefore, desired, bytes.NewReader(newData)); err != nil {
			t.Fatal(err)
		}
		if err := batch.Delete(deletePath, deleteBefore); err != nil {
			t.Fatal(err)
		}
		if err := batch.Commit(context.Background()); err != nil {
			t.Fatalf("commit read-only targets: %v", err)
		}
		mustVerify(t, updatePath, &desired)
		mustVerify(t, deletePath, nil)
		assertNoArtifacts(t, dir)
	})

	t.Run("failed replacement restores read-only attribute", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "target.txt")
		before := writeFileState(t, target, []byte("original"), 0o444)
		newData := []byte("replacement")
		desired := stateFor(newData, 0o444)
		batch := NewBatch()
		if err := batch.Write(context.Background(), target, before, desired, bytes.NewReader(newData)); err != nil {
			t.Fatal(err)
		}

		originalReplace := commitReplace
		injected := errors.New("injected replacement failure")
		commitReplace = func(_, _ string) error { return injected }
		t.Cleanup(func() { commitReplace = originalReplace })

		if err := batch.Commit(context.Background()); !errors.Is(err, injected) {
			t.Fatalf("commit error = %v, want injected failure", err)
		}
		mustVerify(t, target, before)
		assertNoArtifacts(t, dir)
	})
}
