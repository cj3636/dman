//go:build !windows

package inventory

import (
	"context"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestScanRejectsTrackedNonRegularFile(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	pipe := filepath.Join(home, "named-pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Scan(context.Background(), []User{{Name: "alice", Home: home, Paths: []string{"named-pipe"}}}, Options{})
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("got %v, want non-regular-file error", err)
	}
}
