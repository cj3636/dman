package storage

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStoreInventoryIsSortedScopedAndHashed(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for rel, content := range map[string]string{
		".config/z": "z",
		".config/a": "a",
		"ignored":   "no",
	} {
		target, err := store.Path("alice", rel)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	items, err := store.Inventory(context.Background(), []Scope{{User: "alice", Paths: []string{".config/**"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Path != ".config/a" || items[1].Path != ".config/z" {
		t.Fatalf("items = %#v", items)
	}
	for _, item := range items {
		if len(item.State.SHA256) != 64 || item.State.Size != 1 {
			t.Fatalf("bad state: %#v", item.State)
		}
	}
}

func TestStoreRejectsUnsafeUserAndPath(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ user, path string }{
		{user: "..", path: "file"},
		{user: "alice", path: "../file"},
		{user: "alice", path: "/absolute"},
		{user: "alice", path: ".dman-stage-owned"},
	} {
		if _, err := store.Path(tc.user, tc.path); err == nil {
			t.Fatalf("Path(%q, %q) succeeded", tc.user, tc.path)
		}
	}
}

func TestStoreCleansOnlyStagingArtifacts(t *testing.T) {
	root := t.TempDir()
	files := filepath.Join(root, filesDirectory, "alice")
	if err := os.MkdirAll(files, 0o700); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(files, ".dman-stage-dead")
	backup := filepath.Join(files, ".dman-backup-recovery")
	if err := os.WriteFile(stage, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stage, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backup, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatalf("stage still exists: %v", err)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("backup should remain for recovery: %v", err)
	}
}

func TestStoreRejectsSymlinkedRootAndFilesDirectory(t *testing.T) {
	target := t.TempDir()
	rootLink := filepath.Join(t.TempDir(), "root-link")
	if err := os.Symlink(target, rootLink); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation unavailable: %v", err)
		}
		t.Fatal(err)
	}
	if _, err := New(rootLink); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlinked root error = %v", err)
	}

	root := t.TempDir()
	filesTarget := t.TempDir()
	if err := os.Symlink(filesTarget, filepath.Join(root, filesDirectory)); err != nil {
		t.Fatal(err)
	}
	if _, err := New(root); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlinked files directory error = %v", err)
	}
}
