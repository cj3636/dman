package storage

import (
	"strings"
	"testing"
)

func TestStorePathTraversalRejected(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save("u", "../evil.txt", strings.NewReader("bad")); err == nil {
		t.Fatalf("expected traversal error")
	}
	if err := s.Save("u", "dir/../evil.txt", strings.NewReader("bad")); err == nil {
		t.Fatalf("expected nested traversal error")
	}
	if err := s.Save("u", "/abs.txt", strings.NewReader("bad")); err == nil {
		t.Fatalf("expected absolute path error")
	}
	if err := s.Save("u", "./ok.txt", strings.NewReader("ok")); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := s.Save("u", "versions/name..with..dots.txt", strings.NewReader("ok")); err != nil {
		t.Fatalf("unexpected dot filename error: %v", err)
	}
	files, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, f := range files {
		found[f] = true
	}
	if !found["u/ok.txt"] {
		t.Fatalf("expected ok.txt stored, files=%v", files)
	}
	if !found["u/versions/name..with..dots.txt"] {
		t.Fatalf("expected dot filename stored, files=%v", files)
	}
}
