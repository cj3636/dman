//go:build !windows

package atomicfs

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteCreatesPrivateParentDirectories(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "missing-home", "private", "nested")
	target := filepath.Join(parent, "file.txt")
	content := []byte("private")
	desired := stateFor(content, 0o644)

	batch := NewBatch()
	t.Cleanup(func() { _ = batch.Close() })
	if err := batch.Write(context.Background(), target, nil, desired, bytes.NewReader(content)); err != nil {
		t.Fatal(err)
	}
	if err := batch.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}

	for current := parent; current != root; current = filepath.Dir(current) {
		info, err := os.Stat(current)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Fatalf("created directory %q mode = %04o, want 0700", current, got)
		}
	}
}
