package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"sort"
	"strings"
	"sync"
	"testing"
)

type backendFactory func(t *testing.T) Backend

func RunBackendContract(t *testing.T, newBackend backendFactory) {
	t.Run("read_write_list_delete_hash", func(t *testing.T) {
		b := newBackend(t)
		data := []byte("hello")
		if err := b.Save("u", "dir/file.txt", bytes.NewReader(data)); err != nil {
			t.Fatalf("save: %v", err)
		}
		got := readBackendFile(t, b, "u", "dir/file.txt")
		if string(got) != string(data) {
			t.Fatalf("data = %q, want %q", string(got), string(data))
		}
		sum := sha256.Sum256(got)
		if hex.EncodeToString(sum[:]) != "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" {
			t.Fatalf("unexpected hash")
		}
		files, err := b.List()
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		if len(files) != 1 || files[0] != "u/dir/file.txt" {
			t.Fatalf("files = %#v", files)
		}
		if err := b.Delete("u", "dir/file.txt"); err != nil {
			t.Fatalf("delete: %v", err)
		}
		if _, err := b.Open("u", "dir/file.txt"); err == nil {
			t.Fatalf("expected deleted file to be absent")
		}
	})

	t.Run("atomic_replacement_observable", func(t *testing.T) {
		b := newBackend(t)
		if err := b.Save("u", "file.txt", strings.NewReader("old")); err != nil {
			t.Fatal(err)
		}
		if err := b.Save("u", "file.txt", strings.NewReader("new")); err != nil {
			t.Fatal(err)
		}
		if got := string(readBackendFile(t, b, "u", "file.txt")); got != "new" {
			t.Fatalf("got %q, want new", got)
		}
		if err := b.Save("u", "../evil.txt", strings.NewReader("bad")); err == nil {
			t.Fatalf("expected traversal failure")
		}
		if got := string(readBackendFile(t, b, "u", "file.txt")); got != "new" {
			t.Fatalf("valid file changed after failed write: %q", got)
		}
	})

	t.Run("concurrent_access", func(t *testing.T) {
		b := newBackend(t)
		var wg sync.WaitGroup
		for i := 0; i < 10; i++ {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				name := "concurrent/file-" + string(rune('a'+i)) + ".txt"
				if err := b.Save("u", name, strings.NewReader(name)); err != nil {
					t.Errorf("save %s: %v", name, err)
				}
			}()
		}
		wg.Wait()
		files, err := b.List()
		if err != nil {
			t.Fatal(err)
		}
		sort.Strings(files)
		if len(files) != 10 {
			t.Fatalf("expected 10 files got %d: %#v", len(files), files)
		}
	})

	t.Run("backup_restore_by_contract", func(t *testing.T) {
		src := newBackend(t)
		dst := newBackend(t)
		if err := src.Save("u", "a.txt", strings.NewReader("a")); err != nil {
			t.Fatal(err)
		}
		if err := src.Save("u", "dir/b.txt", strings.NewReader("b")); err != nil {
			t.Fatal(err)
		}
		if _, err := CopyBackend(src, dst, nil); err != nil {
			t.Fatal(err)
		}
		if got := string(readBackendFile(t, dst, "u", "a.txt")); got != "a" {
			t.Fatalf("restored a = %q", got)
		}
		if got := string(readBackendFile(t, dst, "u", "dir/b.txt")); got != "b" {
			t.Fatalf("restored b = %q", got)
		}
	})
}

func readBackendFile(t *testing.T, b Backend, user, rel string) []byte {
	t.Helper()
	f, err := b.Open(user, rel)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return data
}
