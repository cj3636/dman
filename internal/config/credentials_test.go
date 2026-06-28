package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveAuthTokenPrecedence(t *testing.T) {
	t.Setenv("DMAN_AUTH_TOKEN", "from-env")
	c := &Config{Credential: "env:OTHER_TOKEN"}
	if err := c.ResolveAuthToken("from-flag"); err != nil {
		t.Fatal(err)
	}
	if got := c.BearerToken(); got != "from-flag" {
		t.Fatalf("token = %q, want flag override", got)
	}

	c = &Config{Credential: "env:OTHER_TOKEN"}
	if err := c.ResolveAuthToken(""); err != nil {
		t.Fatal(err)
	}
	if got := c.BearerToken(); got != "from-env" {
		t.Fatalf("token = %q, want env override", got)
	}
}

func TestResolveAuthTokenUsesConfiguredCredential(t *testing.T) {
	t.Setenv("OTHER_TOKEN", "configured")
	c := &Config{Credential: "env:OTHER_TOKEN"}
	if err := c.ResolveAuthToken(""); err != nil {
		t.Fatal(err)
	}
	if got := c.BearerToken(); got != "configured" {
		t.Fatalf("token = %q, want configured credential", got)
	}
}

func TestResolveCredentialEnvAndFile(t *testing.T) {
	t.Setenv("DMAN_TEST_TOKEN", "env-token")
	if got, err := ResolveCredential("$DMAN_TEST_TOKEN"); err != nil || got != "env-token" {
		t.Fatalf("$ env credential = %q, %v", got, err)
	}
	if got, err := ResolveCredential("env:DMAN_TEST_TOKEN"); err != nil || got != "env-token" {
		t.Fatalf("env credential = %q, %v", got, err)
	}

	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("file-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveCredential("file:" + path); err != nil || got != "file-token" {
		t.Fatalf("file credential = %q, %v", got, err)
	}
}
