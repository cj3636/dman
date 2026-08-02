package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"git.tyss.io/cj3636/dman/internal/plan"
)

func TestVersionDoesNotLoadConfiguration(t *testing.T) {
	var output bytes.Buffer
	err := Execute(context.Background(), []string{"--config", filepath.Join(t.TempDir(), "missing.yaml"), "version"}, strings.NewReader(""), &output, &output)
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if got := output.String(); !strings.HasPrefix(got, "dman ") {
		t.Fatalf("version output = %q", got)
	}
}

func TestRenderPlanUsesCanonicalOrderAndID(t *testing.T) {
	operation, err := plan.Build(plan.Publish, false, []plan.Item{
		{User: "alice", Path: "z.txt", State: testState("z")},
		{User: "alice", Path: "a.txt", State: testState("a")},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var first, second bytes.Buffer
	if err := renderPlan(&first, operation, true); err != nil {
		t.Fatal(err)
	}
	if err := renderPlan(&second, operation, true); err != nil {
		t.Fatal(err)
	}
	if first.String() != second.String() {
		t.Fatal("rendered plan changed between calls")
	}
	output := first.String()
	if !strings.Contains(output, "Plan "+operation.ID) {
		t.Fatalf("output does not contain plan ID: %q", output)
	}
	if strings.Index(output, "alice:a.txt") > strings.Index(output, "alice:z.txt") {
		t.Fatalf("actions are not rendered in canonical order: %q", output)
	}
}

func TestConfirmationIsFailClosed(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"\n", false},
		{"no\n", false},
		{"y\n", true},
		{"YES\n", true},
	}
	for _, test := range tests {
		t.Run(strings.TrimSpace(test.input), func(t *testing.T) {
			app := &application{in: strings.NewReader(test.input), out: &bytes.Buffer{}}
			got, err := app.confirm(context.Background(), strings.Repeat("0", 64))
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("confirm(%q) = %v, want %v", test.input, got, test.want)
			}
		})
	}
}

func TestConfirmationHonorsCancellation(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	app := &application{in: reader, out: &bytes.Buffer{}}
	if _, err := app.confirm(ctx, strings.Repeat("0", 64)); !errors.Is(err, context.Canceled) {
		t.Fatalf("confirmation error = %v, want context cancellation", err)
	}
}

func TestExitCodes(t *testing.T) {
	if got := ExitCode(nil); got != 0 {
		t.Fatalf("success exit code = %d", got)
	}
	if got := ExitCode(fmtWrap(context.Canceled)); got != 130 {
		t.Fatalf("cancel exit code = %d", got)
	}
	if got := ExitCode(&usageError{err: errors.New("bad config")}); got != 2 {
		t.Fatalf("usage exit code = %d", got)
	}
	if got := ExitCode(errors.New("network")); got != 1 {
		t.Fatalf("operational exit code = %d", got)
	}
}

func fmtWrap(err error) error { return errors.Join(errors.New("operation failed"), err) }

func testState(content string) plan.FileState {
	digest := sha256.Sum256([]byte(content))
	return plan.FileState{Size: int64(len(content)), SHA256: hex.EncodeToString(digest[:]), Mode: 0o600}
}
