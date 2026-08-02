package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadAppliesDefaultsAndResolvesRelativePaths(t *testing.T) {
	dir := t.TempDir()
	fileName := writeConfig(t, dir, `
users:
  alice:
    home: homes/alice
    paths:
      - .bashrc
`)

	cfg, err := Load(fileName)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ServerURL != DefaultServerURL || cfg.Listen != DefaultListen || cfg.Token != DefaultToken {
		t.Fatalf("string defaults not applied: %#v", cfg)
	}
	if cfg.Timeout != DefaultTimeout || cfg.MaxFileSize != DefaultMaxFileSize || cfg.MaxOperationSize != DefaultMaxOperationSize {
		t.Fatalf("numeric defaults not applied: %#v", cfg)
	}
	if want := filepath.Join(dir, DefaultDataDir); cfg.DataDir != want {
		t.Fatalf("DataDir = %q, want %q", cfg.DataDir, want)
	}
	if want := filepath.Join(dir, "homes", "alice"); cfg.Users["alice"].Home != want {
		t.Fatalf("Home = %q, want %q", cfg.Users["alice"].Home, want)
	}
	if _, err := os.Stat(cfg.Users["alice"].Home); !os.IsNotExist(err) {
		t.Fatalf("Load unexpectedly required or created home, stat error = %v", err)
	}
}

func TestLoadPreservesExplicitCanonicalValues(t *testing.T) {
	dir := t.TempDir()
	fileName := writeConfig(t, dir, `
server_url: https://sync.example.test/
listen: :7443
data_dir: state
token: plaintext-token
timeout: 45s
max_file_size: 1024
max_operation_size: 4096
users:
  bob:
    home: bob-home
    paths:
      - config/*.yaml
      - '!config/private.yaml'
`)

	cfg, err := Load(fileName)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ServerURL != "https://sync.example.test/" || cfg.Listen != ":7443" || cfg.Token != "plaintext-token" {
		t.Fatalf("explicit values changed: %#v", cfg)
	}
	if cfg.Timeout.Duration() != 45*time.Second || cfg.MaxFileSize != 1024 || cfg.MaxOperationSize != 4096 {
		t.Fatalf("explicit limits changed: %#v", cfg)
	}
	if cfg.DataDir != filepath.Join(dir, "state") {
		t.Fatalf("DataDir = %q", cfg.DataDir)
	}
}

func TestLoadExpandsOnlySupportedTildeHomes(t *testing.T) {
	currentHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	fileName := writeConfig(t, dir, `
users:
  alice:
    home: "~"
    paths: [.bashrc]
  bob:
    home: ~/profiles/bob
    paths: [.profile]
`)

	cfg, err := Load(fileName)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Users["alice"].Home != filepath.Clean(currentHome) {
		t.Fatalf("~ home = %q, want %q", cfg.Users["alice"].Home, currentHome)
	}
	if want := filepath.Join(currentHome, "profiles", "bob"); cfg.Users["bob"].Home != want {
		t.Fatalf("~/ home = %q, want %q", cfg.Users["bob"].Home, want)
	}

	bad := writeConfig(t, t.TempDir(), `
users:
  alice:
    home: ~someone
    paths: [.bashrc]
`)
	if _, err := Load(bad); err == nil || !strings.Contains(err.Error(), "unsupported tilde") {
		t.Fatalf("Load(~someone) error = %v", err)
	}
}

func TestLoadRejectsUnknownDuplicateAndTrailingYAML(t *testing.T) {
	tests := map[string]string{
		"unknown top-level": `
unknown: true
users:
  alice: {home: alice, paths: [.bashrc]}
`,
		"unknown nested": `
users:
  alice:
    home: alice
    paths: [.bashrc]
    track: [.profile]
`,
		"legacy field": `
auth_token: old
users:
  alice: {home: alice, paths: [.bashrc]}
`,
		"duplicate key": `
server_url: http://127.0.0.1:7099
server_url: http://127.0.0.1:7100
users:
  alice: {home: alice, paths: [.bashrc]}
`,
		"duplicate nested key": `
users:
  alice:
    home: one
    home: two
    paths: [.bashrc]
`,
		"trailing document": `
users:
  alice: {home: alice, paths: [.bashrc]}
---
users:
  bob: {home: bob, paths: [.profile]}
`,
		"trailing empty document": `
users:
  alice: {home: alice, paths: [.bashrc]}
---
`,
	}

	for name, contents := range tests {
		t.Run(name, func(t *testing.T) {
			fileName := writeConfig(t, t.TempDir(), contents)
			if _, err := Load(fileName); err == nil {
				t.Fatal("Load() unexpectedly succeeded")
			}
		})
	}
}

func TestLoadRejectsExplicitInvalidDefaultableValues(t *testing.T) {
	tests := map[string]string{
		"empty server_url":       `server_url: ""`,
		"empty listen":           `listen: ""`,
		"empty data_dir":         `data_dir: ""`,
		"whitespace data_dir":    `data_dir: " state "`,
		"empty token":            `token: ""`,
		"zero max_file_size":     `max_file_size: 0`,
		"negative max_file_size": `max_file_size: -1`,
		"zero operation size":    `max_operation_size: 0`,
	}
	for name, invalidField := range tests {
		t.Run(name, func(t *testing.T) {
			contents := invalidField + `
users:
  alice: {home: alice, paths: [.bashrc]}
`
			if _, err := Load(writeConfig(t, t.TempDir(), contents)); err == nil {
				t.Fatal("Load() unexpectedly succeeded")
			}
		})
	}
}

func TestValidateRejectsInvalidServerURLs(t *testing.T) {
	invalid := []string{
		"",
		"ftp://example.test",
		"http://",
		"http://user@example.test",
		"http://example.test/base",
		"http://example.test?query=1",
		"http://example.test#fragment",
		"http://example.test:",
		"http://example.test:70000",
	}
	for _, value := range invalid {
		t.Run(value, func(t *testing.T) {
			cfg := validResolvedConfig(t)
			cfg.ServerURL = value
			if err := cfg.Validate(); err == nil {
				t.Fatal("Validate() unexpectedly succeeded")
			}
		})
	}
}

func TestValidateRejectsInvalidListenAddresses(t *testing.T) {
	invalid := []string{"", "localhost", "localhost:0", "localhost:70000", "bad host:7099", "http://localhost:7099"}
	for _, value := range invalid {
		t.Run(value, func(t *testing.T) {
			cfg := validResolvedConfig(t)
			cfg.Listen = value
			if err := cfg.Validate(); err == nil {
				t.Fatal("Validate() unexpectedly succeeded")
			}
		})
	}
}

func TestValidateRejectsInvalidUsersAndPaths(t *testing.T) {
	tests := map[string]map[string]User{
		"no users":            {},
		"unsafe user":         {"../alice": {Home: testAbsolutePath("alice"), Paths: []string{".bashrc"}}},
		"reserved user":       {"CON": {Home: testAbsolutePath("alice"), Paths: []string{".bashrc"}}},
		"case collision":      {"Alice": {Home: testAbsolutePath("alice"), Paths: []string{".bashrc"}}, "alice": {Home: testAbsolutePath("alice2"), Paths: []string{".profile"}}},
		"empty home":          {"alice": {Home: "", Paths: []string{".bashrc"}}},
		"relative final home": {"alice": {Home: "alice", Paths: []string{".bashrc"}}},
		"no paths":            {"alice": {Home: testAbsolutePath("alice")}},
		"absolute path":       {"alice": {Home: testAbsolutePath("alice"), Paths: []string{"/etc/passwd"}}},
		"parent traversal":    {"alice": {Home: testAbsolutePath("alice"), Paths: []string{"../secret"}}},
		"nested traversal":    {"alice": {Home: testAbsolutePath("alice"), Paths: []string{"config/../secret"}}},
		"backslash path":      {"alice": {Home: testAbsolutePath("alice"), Paths: []string{`config\file`}}},
		"bad glob":            {"alice": {Home: testAbsolutePath("alice"), Paths: []string{"[broken"}}},
		"duplicate path":      {"alice": {Home: testAbsolutePath("alice"), Paths: []string{".bashrc", ".bashrc"}}},
		"only exclusions":     {"alice": {Home: testAbsolutePath("alice"), Paths: []string{"!.secrets"}}},
		"empty path":          {"alice": {Home: testAbsolutePath("alice"), Paths: []string{""}}},
		"whitespace path":     {"alice": {Home: testAbsolutePath("alice"), Paths: []string{" .bashrc"}}},
		"noncanonical path":   {"alice": {Home: testAbsolutePath("alice"), Paths: []string{"./.bashrc"}}},
		"empty path segment":  {"alice": {Home: testAbsolutePath("alice"), Paths: []string{"config//file"}}},
		"trailing separator":  {"alice": {Home: testAbsolutePath("alice"), Paths: []string{"foo/"}}},
	}

	for name, users := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := validResolvedConfig(t)
			cfg.Users = users
			if err := cfg.Validate(); err == nil {
				t.Fatal("Validate() unexpectedly succeeded")
			}
		})
	}
}

func TestValidateUsesCanonicalPathutilSyntax(t *testing.T) {
	cfg := validResolvedConfig(t)
	cfg.Users = map[string]User{
		"alice.smith": {
			Home:  testAbsolutePath("alice"),
			Paths: []string{"docs/{guide,reference}.md", "!docs/private/**"},
		},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() rejected pathutil-valid syntax: %v", err)
	}
}

func TestLoadRejectsMissingOrEmptyHomeBeforeResolution(t *testing.T) {
	tests := map[string]string{
		"missing": `
users:
  alice:
    paths: [.bashrc]
`,
		"empty": `
users:
  alice:
    home: ""
    paths: [.bashrc]
`,
	}
	for name, contents := range tests {
		t.Run(name, func(t *testing.T) {
			if cfg, err := Load(writeConfig(t, t.TempDir(), contents)); err == nil {
				t.Fatalf("Load() unexpectedly succeeded with home %q", cfg.Users["alice"].Home)
			}
		})
	}
}

func TestLoadDoesNotInventUsersOrPaths(t *testing.T) {
	if _, err := Load(writeConfig(t, t.TempDir(), `{}`)); err == nil {
		t.Fatal("Load() invented a default user")
	}
	contents := `
users:
  alice:
    home: alice
`
	if _, err := Load(writeConfig(t, t.TempDir(), contents)); err == nil {
		t.Fatal("Load() invented default paths")
	}
}

func TestLoadRejectsOversizedConfiguration(t *testing.T) {
	fileName := filepath.Join(t.TempDir(), "dman.yaml")
	if err := os.WriteFile(fileName, []byte(strings.Repeat("#", maxConfigSize+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(fileName); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("Load() error = %v, want size-limit error", err)
	}
}

func TestValidateRejectsInvalidLimits(t *testing.T) {
	tests := map[string]func(*Config){
		"timeout":             func(c *Config) { c.Timeout = 0 },
		"file size":           func(c *Config) { c.MaxFileSize = -1 },
		"operation size":      func(c *Config) { c.MaxOperationSize = -1 },
		"operation size max":  func(c *Config) { c.MaxOperationSize = int64(^uint64(0) >> 1) },
		"file over operation": func(c *Config) { c.MaxFileSize = c.MaxOperationSize + 1 },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := validResolvedConfig(t)
			mutate(cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatal("Validate() unexpectedly succeeded")
			}
		})
	}
}

func TestDurationYAMLRejectsNonpositiveAndMalformedValues(t *testing.T) {
	for _, value := range []string{"0s", "-1s", "forever", "120"} {
		t.Run(value, func(t *testing.T) {
			contents := "timeout: " + value + `
users:
  alice: {home: alice, paths: [.bashrc]}
`
			if _, err := Load(writeConfig(t, t.TempDir(), contents)); err == nil {
				t.Fatal("Load() unexpectedly succeeded")
			}
		})
	}
}

func TestUserListIsSortedAndDefensive(t *testing.T) {
	cfg := &Config{Users: map[string]User{
		"zoe":   {Home: "z", Paths: []string{"z"}},
		"alice": {Home: "a", Paths: []string{"a"}},
	}}
	users := cfg.UserList()
	if len(users) != 2 || users[0].Name != "alice" || users[1].Name != "zoe" {
		t.Fatalf("UserList() = %#v", users)
	}
	users[0].Paths[0] = "changed"
	if cfg.Users["alice"].Paths[0] != "a" {
		t.Fatal("UserList exposed the configuration's path slice")
	}
}

func validResolvedConfig(t *testing.T) *Config {
	t.Helper()
	return &Config{
		ServerURL:        DefaultServerURL,
		Listen:           DefaultListen,
		DataDir:          t.TempDir(),
		Token:            "plaintext-token",
		Timeout:          DefaultTimeout,
		MaxFileSize:      DefaultMaxFileSize,
		MaxOperationSize: DefaultMaxOperationSize,
		Users: map[string]User{
			"alice": {Home: testAbsolutePath("alice"), Paths: []string{".bashrc"}},
		},
	}
}

func testAbsolutePath(name string) string {
	return filepath.Join(filepath.VolumeName(os.TempDir())+string(filepath.Separator), "dman-config-test", name)
}

func writeConfig(t *testing.T, dir, contents string) string {
	t.Helper()
	fileName := filepath.Join(dir, "dman.yaml")
	if err := os.WriteFile(fileName, []byte(strings.TrimSpace(contents)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return fileName
}
