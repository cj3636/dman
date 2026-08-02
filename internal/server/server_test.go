package server

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.tyss.io/cj3636/dman/internal/config"
	"git.tyss.io/cj3636/dman/internal/storage"
)

func TestNewHandlerCleansCrashLeftInstallSnapshot(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	store, err := storage.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	artifact := filepath.Join(dataDir, installArchivePrefix+"orphan.tar")
	if err := os.WriteFile(artifact, []byte("sensitive snapshot"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(artifact, 0o444); err != nil {
		t.Fatal(err)
	}
	cfg := serverTestConfig(t, dataDir)
	if _, err := NewHandler(cfg, store, "server-token", slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(artifact); !os.IsNotExist(err) {
		t.Fatalf("install snapshot remains after startup: %v", err)
	}
}

func TestNewHandlerRejectsMismatchedStorageRoot(t *testing.T) {
	configured := filepath.Join(t.TempDir(), "configured")
	actual := filepath.Join(t.TempDir(), "actual")
	store, err := storage.New(actual)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewHandler(serverTestConfig(t, configured), store, "server-token", nil); err == nil {
		t.Fatal("NewHandler accepted storage outside configured data_dir")
	}
}

func serverTestConfig(t *testing.T, dataDir string) *config.Config {
	t.Helper()
	return &config.Config{
		ServerURL:        "http://127.0.0.1:7099",
		Listen:           "127.0.0.1:7099",
		DataDir:          dataDir,
		Token:            "server-token",
		Timeout:          config.Duration(time.Minute),
		MaxFileSize:      1 << 20,
		MaxOperationSize: 4 << 20,
		Users: map[string]config.User{
			"alice": {Home: t.TempDir(), Paths: []string{"file"}},
		},
	}
}
