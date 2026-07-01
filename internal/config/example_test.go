package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExampleYAMLLoadsAndValidates(t *testing.T) {
	out, err := ExampleYAML()
	if err != nil {
		t.Fatalf("example yaml: %v", err)
	}

	path := filepath.Join(t.TempDir(), "dman.yaml")
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load example: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate example: %v", err)
	}
}

func TestDocsConfigMatchesGeneratedExample(t *testing.T) {
	want, err := ExampleYAML()
	if err != nil {
		t.Fatalf("example yaml: %v", err)
	}
	got, err := os.ReadFile(filepath.Join("..", "..", "docs", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("docs/config.yaml is out of date; regenerate it with `dman config example`")
	}
}
