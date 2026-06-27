package storage

import (
	"os"
	"testing"

	"git.tyss.io/cj3636/dman/internal/config"
)

func TestDiskBackendContract(t *testing.T) {
	RunBackendContract(t, func(t *testing.T) Backend {
		t.Helper()
		b, err := New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return b
	})
}

func TestRedisMemBackendContract(t *testing.T) {
	RunBackendContract(t, func(t *testing.T) Backend {
		t.Helper()
		b, err := NewRedisMemBackend(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return b
	})
}

func TestMariaScaffoldBackendContract(t *testing.T) {
	RunBackendContract(t, func(t *testing.T) Backend {
		t.Helper()
		b, err := NewMariaScaffoldBackend(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return b
	})
}

func TestMariaRealBackendContractOptional(t *testing.T) {
	addr := os.Getenv("DMAN_TEST_MARIA_ADDR")
	socket := os.Getenv("DMAN_TEST_MARIA_SOCKET")
	db := os.Getenv("DMAN_TEST_MARIA_DB")
	user := os.Getenv("DMAN_TEST_MARIA_USER")
	pass := os.Getenv("DMAN_TEST_MARIA_PASS")
	if db == "" || user == "" || (addr == "" && socket == "") {
		t.Skip("MariaDB env vars not set")
	}
	RunBackendContract(t, func(t *testing.T) Backend {
		t.Helper()
		cfg := &config.Config{
			ServerURL:     "http://x",
			StorageDriver: "mariadb-primary",
			Users:         map[string]config.User{"u": {Home: "/h/"}},
			Maria:         config.Maria{Addr: addr, Socket: socket, DB: db, User: user, Password: pass},
		}
		if err := cfg.Validate(); err != nil {
			t.Fatal(err)
		}
		b, err := NewBackend(cfg, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return b
	})
}
