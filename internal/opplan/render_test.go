package opplan

import (
	"bytes"
	"strings"
	"testing"
)

func TestWriteSummaryAndVerbose(t *testing.T) {
	plan := New("publish")
	plan.Add(FileAction{User: "alice", Path: ".bashrc", Type: ActionCreate, Bytes: 12})
	var summary bytes.Buffer
	if err := Write(&summary, plan, OutputOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary.String(), "publish plan: create=1") {
		t.Fatalf("missing summary: %q", summary.String())
	}
	if strings.Contains(summary.String(), ".bashrc") {
		t.Fatalf("summary should not include per-file detail: %q", summary.String())
	}

	var verbose bytes.Buffer
	if err := Write(&verbose, plan, OutputOptions{Verbose: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(verbose.String(), "create\talice\t.bashrc\t12") {
		t.Fatalf("missing verbose action: %q", verbose.String())
	}
}

func TestWriteJSON(t *testing.T) {
	plan := New("install")
	plan.Add(FileAction{User: "root", Path: ".profile", Type: ActionUpdate, Bytes: 4})
	var out bytes.Buffer
	if err := Write(&out, plan, OutputOptions{JSON: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"operation": "install"`) || !strings.Contains(out.String(), `"updates"`) {
		t.Fatalf("unexpected json: %q", out.String())
	}
}
