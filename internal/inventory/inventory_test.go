package inventory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"git.tyss.io/cj3636/dman/internal/plan"
)

func TestScanReturnsDeterministicHashRichInventory(t *testing.T) {
	t.Parallel()
	aliceHome := t.TempDir()
	bobHome := t.TempDir()
	writeFile(t, aliceHome, ".bashrc", "shell", 0o644)
	writeFile(t, aliceHome, "docs/guide.md", "guide", 0o644)
	writeFile(t, aliceHome, "docs/bin/run.sh", "#!/bin/sh\n", 0o755)
	writeFile(t, aliceHome, "docs/private/token", "secret", 0o600)
	writeFile(t, aliceHome, "configs/dev.yaml", "dev", 0o644)
	writeFile(t, aliceHome, "configs/prod.yaml", "prod", 0o644)
	writeFile(t, aliceHome, "configs/test.yaml", "test", 0o644)
	writeFile(t, aliceHome, "untracked", "ignore", 0o644)
	writeFile(t, bobHome, "profile", "bob", 0o600)

	users := []User{
		{Name: "bob", Home: bobHome, Paths: []string{"profile"}},
		{Name: "alice", Home: aliceHome, Paths: []string{
			"docs", ".bashrc", "configs/{dev,prod}.yaml", "docs", "!docs/private",
		}},
	}
	got, err := Scan(context.Background(), users, Options{})
	if err != nil {
		t.Fatal(err)
	}
	wantPaths := []string{
		"alice:.bashrc",
		"alice:configs/dev.yaml",
		"alice:configs/prod.yaml",
		"alice:docs/bin/run.sh",
		"alice:docs/guide.md",
		"bob:profile",
	}
	if len(got) != len(wantPaths) {
		t.Fatalf("got %d items, want %d: %+v", len(got), len(wantPaths), got)
	}
	for i, item := range got {
		if key := item.User + ":" + item.Path; key != wantPaths[i] {
			t.Errorf("item %d = %s, want %s", i, key, wantPaths[i])
		}
		if err := plan.ValidateFileState(item.State); err != nil {
			t.Errorf("invalid state for %s: %v", item.Path, err)
		}
	}
	assertState(t, got[0], "shell", modeOf(t, filepath.Join(aliceHome, ".bashrc")))
	assertState(t, got[3], "#!/bin/sh\n", modeOf(t, filepath.Join(aliceHome, "docs/bin/run.sh")))

	again, err := Scan(context.Background(), []User{users[1], users[0]}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, again) {
		t.Fatalf("inventory changed with input order:\nfirst:  %+v\nsecond: %+v", got, again)
	}
}

func TestScanMissingTrackedPathIsEmpty(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	got, err := Scan(context.Background(), []User{{Name: "alice", Home: home, Paths: []string{"missing", "also-missing/**"}}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want canonical empty inventory", got)
	}
}

func TestScanMissingHomePolicy(t *testing.T) {
	t.Parallel()
	home := filepath.Join(t.TempDir(), "new-home")
	user := []User{{Name: "alice", Home: home, Paths: []string{".bashrc"}}}
	if _, err := Scan(context.Background(), user, Options{}); err == nil {
		t.Fatal("publish-style scan accepted missing home")
	}
	got, err := Scan(context.Background(), user, Options{AllowMissingHomes: true})
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want canonical empty inventory", got)
	}
}

func TestScanRejectsCanceledOrNilContext(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	user := []User{{Name: "alice", Home: home, Paths: []string{"missing"}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Scan(ctx, user, Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context canceled", err)
	}
	var nilContext context.Context
	if _, err := Scan(nilContext, user, Options{}); err == nil {
		t.Fatal("nil context succeeded")
	}
}

func TestScanRejectsInvalidDefinitions(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	homeFile := filepath.Join(home, "not-a-directory")
	if err := os.WriteFile(homeFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		users []User
	}{
		{"duplicate users", []User{{Name: "alice", Home: home, Paths: []string{"a"}}, {Name: "alice", Home: home, Paths: []string{"b"}}}},
		{"bad user", []User{{Name: "..", Home: home, Paths: []string{"a"}}}},
		{"relative home", []User{{Name: "alice", Home: "relative", Paths: []string{"a"}}}},
		{"empty home", []User{{Name: "alice", Paths: []string{"a"}}}},
		{"home is file", []User{{Name: "alice", Home: homeFile, Paths: []string{"a"}}}},
		{"no include", []User{{Name: "alice", Home: home, Paths: []string{"!private"}}}},
		{"bad pattern", []User{{Name: "alice", Home: home, Paths: []string{"../escape"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := Scan(context.Background(), tt.users, Options{}); err == nil {
				t.Fatal("Scan succeeded")
			}
		})
	}
}

func TestScanRejectsTrackedSymlink(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "link")
	if err := os.Symlink(outside, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation unavailable: %v", err)
		}
		t.Fatal(err)
	}
	_, err := Scan(context.Background(), []User{{Name: "alice", Home: home, Paths: []string{"link"}}}, Options{})
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("got %v, want symlink error", err)
	}
}

func TestScanRejectsSymlinkHome(t *testing.T) {
	t.Parallel()
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation unavailable: %v", err)
		}
		t.Fatal(err)
	}
	_, err := Scan(context.Background(), []User{{Name: "alice", Home: link, Paths: []string{"file"}}}, Options{})
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("got %v, want symlink error", err)
	}
}

func TestScanRejectsSymlinkAncestor(t *testing.T) {
	t.Parallel()
	target := t.TempDir()
	if err := os.Mkdir(filepath.Join(target, "home"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "linked-parent")
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation unavailable: %v", err)
		}
		t.Fatal(err)
	}
	home := filepath.Join(link, "home")
	_, err := Scan(context.Background(), []User{{Name: "alice", Home: home, Paths: []string{"file"}}}, Options{})
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("got %v, want ancestor symlink error", err)
	}
}

func TestScanLiteralDirectoryIncludesDescendants(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	writeFile(t, home, "tree/a", "a", 0o644)
	writeFile(t, home, "tree/nested/b", "b", 0o644)
	got, err := Scan(context.Background(), []User{{Name: "alice", Home: home, Paths: []string{"tree"}}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Path != "tree/a" || got[1].Path != "tree/nested/b" {
		t.Fatalf("unexpected items: %+v", got)
	}
}

func TestScanIgnoresReservedTransactionArtifacts(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	writeFile(t, home, "normal.txt", "normal", 0o600)
	writeFile(t, home, ".dman-stage-dead", "partial", 0o600)
	writeFile(t, home, "nested/.dman-backup-recovery", "original", 0o600)
	writeFile(t, home, ".dman-backup-tree/hidden.txt", "hidden", 0o600)

	got, err := Scan(context.Background(), []User{{Name: "alice", Home: home, Paths: []string{"**"}}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Path != "normal.txt" {
		t.Fatalf("inventory included reserved transaction artifacts: %+v", got)
	}
}

func writeFile(t *testing.T, home, rel, contents string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func modeOf(t *testing.T, path string) uint32 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return uint32(info.Mode().Perm())
}

func assertState(t *testing.T, item plan.Item, contents string, mode uint32) {
	t.Helper()
	digest := sha256.Sum256([]byte(contents))
	wantHash := hex.EncodeToString(digest[:])
	if item.State.Size != int64(len(contents)) || item.State.SHA256 != wantHash || item.State.Mode != mode {
		t.Fatalf("state for %s = %+v, want size=%d hash=%s mode=%#o", item.Path, item.State, len(contents), wantHash, mode)
	}
}
