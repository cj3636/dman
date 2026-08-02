package config

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestExampleYAMLIsDeterministicCompleteAndStrictlyLoadable(t *testing.T) {
	first, err := ExampleYAML()
	if err != nil {
		t.Fatalf("ExampleYAML() error = %v", err)
	}
	second, err := ExampleYAML()
	if err != nil {
		t.Fatalf("second ExampleYAML() error = %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("ExampleYAML() is nondeterministic")
	}

	for _, field := range []string{
		"server_url:",
		"listen:",
		"data_dir:",
		"token:",
		"timeout:",
		"max_file_size:",
		"max_operation_size:",
		"users:",
		"home:",
		"paths:",
	} {
		if !strings.Contains(string(first), field) {
			t.Fatalf("example is missing %q:\n%s", field, first)
		}
	}
	for _, value := range []string{
		DefaultServerURL,
		DefaultListen,
		DefaultDataDir,
		DefaultToken,
		DefaultTimeout.String(),
	} {
		if !strings.Contains(string(first), value) {
			t.Fatalf("example is missing default value %q:\n%s", value, first)
		}
	}

	dir := t.TempDir()
	fileName := filepath.Join(dir, "dman.yaml")
	if err := os.WriteFile(fileName, first, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(fileName)
	if err != nil {
		t.Fatalf("strictly load example: %v\n%s", err, first)
	}
	if len(cfg.Users) != 1 || len(cfg.Users["alice"].Paths) != 3 {
		t.Fatalf("example users = %#v", cfg.Users)
	}
	if cfg.MaxFileSize != DefaultMaxFileSize || cfg.MaxOperationSize != DefaultMaxOperationSize {
		t.Fatalf("example limits do not match defaults: %#v", cfg)
	}
}

func TestExampleYAMLRoundTripsThroughCanonicalStructure(t *testing.T) {
	example, err := ExampleYAML()
	if err != nil {
		t.Fatal(err)
	}
	var decoded Config
	decoder := yaml.NewDecoder(bytes.NewReader(example))
	decoder.KnownFields(true)
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("decode generated example: %v", err)
	}
	encoded, err := yaml.Marshal(decoded)
	if err != nil {
		t.Fatalf("marshal canonical config: %v", err)
	}
	var roundTrip Config
	roundTripDecoder := yaml.NewDecoder(bytes.NewReader(encoded))
	roundTripDecoder.KnownFields(true)
	if err := roundTripDecoder.Decode(&roundTrip); err != nil {
		t.Fatalf("decode canonical round trip: %v", err)
	}
	if roundTrip.Timeout != DefaultTimeout || roundTrip.Token != DefaultToken || len(roundTrip.Users["alice"].Paths) != 3 {
		t.Fatalf("round trip changed values: %#v", roundTrip)
	}
}

func TestCommittedConfigExampleMatchesGenerator(t *testing.T) {
	generated, err := ExampleYAML()
	if err != nil {
		t.Fatalf("ExampleYAML() error = %v", err)
	}
	fileName := filepath.Join(repositoryRoot(t), "docs", "config.yaml")
	committed, err := os.ReadFile(fileName)
	if err != nil {
		t.Fatalf("read committed example %s: %v", fileName, err)
	}
	if !bytes.Equal(committed, generated) {
		t.Fatalf("%s has drifted from config.ExampleYAML(); regenerate the committed example", fileName)
	}
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	var starts []string
	if _, sourceFile, _, ok := runtime.Caller(0); ok {
		starts = append(starts, filepath.Dir(sourceFile))
	}
	if workingDirectory, err := os.Getwd(); err == nil {
		starts = append(starts, workingDirectory)
	}

	const moduleDeclaration = "module git.tyss.io/cj3636/dman"
	for _, start := range starts {
		directory, err := filepath.Abs(start)
		if err != nil {
			continue
		}
		for {
			moduleFile := filepath.Join(directory, "go.mod")
			contents, err := os.ReadFile(moduleFile)
			if err == nil && strings.Contains(string(contents), moduleDeclaration) {
				return directory
			}
			parent := filepath.Dir(directory)
			if parent == directory {
				break
			}
			directory = parent
		}
	}
	t.Fatal("could not locate repository root from the test source or working directory")
	return ""
}
