//go:build unix

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRequiresPrivatePermissionsForPlaintextToken(t *testing.T) {
	dir := t.TempDir()
	fileName := writeConfig(t, dir, `
token: plaintext-token
users:
  alice:
    home: home
    paths: [file]
`)
	if err := os.Chmod(fileName, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(fileName); err == nil || !strings.Contains(err.Error(), "permissions 0600") {
		t.Fatalf("Load() error = %v, want private-permission error", err)
	}

	fileName = writeConfig(t, dir, `
token: env:DMAN_TOKEN
users:
  alice:
    home: home
    paths: [file]
`)
	if err := os.Chmod(fileName, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(fileName); err != nil {
		t.Fatalf("environment-token config should not require secret file permissions: %v", err)
	}

	if err := os.Chmod(fileName, 0o666); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(fileName); err == nil || !strings.Contains(err.Error(), "must not be group- or other-writable") {
		t.Fatalf("Load() error = %v, want config integrity permission error", err)
	}
}

func TestLoadRejectsSymlinkedConfig(t *testing.T) {
	dir := t.TempDir()
	target := writeConfig(t, dir, `
token: env:DMAN_TOKEN
users:
  alice:
    home: home
    paths: [file]
`)
	link := filepath.Join(dir, "linked.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(link); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("Load() error = %v, want symlink rejection", err)
	}
}
