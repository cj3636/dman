package opplan

import (
	"strings"
	"testing"
)

func TestEvaluateSafetyRecognizesInitialSync(t *testing.T) {
	plan := New("publish")
	plan.Add(FileAction{User: "alice", Path: ".bashrc", Type: ActionCreate, Bytes: 10})
	result := EvaluateSafety(plan, SafetyThresholds{RefuseChangePercent: 1, WarnChangePercent: 1}, false)
	if !result.InitialSync {
		t.Fatal("expected initial sync")
	}
	if result.Refused || len(plan.Errors) != 0 {
		t.Fatalf("initial sync should not be refused: %#v", plan.Errors)
	}
}

func TestEvaluateSafetyRefusesLargeDeltaAndAllowsOverride(t *testing.T) {
	plan := New("install")
	plan.Add(FileAction{User: "alice", Path: "same", Type: ActionUnchanged, Bytes: 100})
	plan.Add(FileAction{User: "alice", Path: "changed", Type: ActionUpdate, Bytes: 100})
	result := EvaluateSafety(plan, SafetyThresholds{RefuseChangePercent: 50, WarnChangePercent: 10, RefuseBytesPercent: 200}, false)
	if !result.Refused {
		t.Fatal("expected refusal")
	}
	if len(plan.Errors) == 0 || !strings.Contains(plan.Errors[0], "--allow-large-delta") {
		t.Fatalf("expected override guidance, got %#v", plan.Errors)
	}

	allowed := New("install")
	allowed.Add(FileAction{User: "alice", Path: "same", Type: ActionUnchanged, Bytes: 100})
	allowed.Add(FileAction{User: "alice", Path: "changed", Type: ActionUpdate, Bytes: 100})
	allowedResult := EvaluateSafety(allowed, SafetyThresholds{RefuseChangePercent: 50, WarnChangePercent: 10, RefuseBytesPercent: 200}, true)
	if allowedResult.Refused || len(allowed.Errors) != 0 {
		t.Fatalf("override should not refuse: %#v", allowed.Errors)
	}
	if len(allowed.Warnings) == 0 || !strings.Contains(allowed.Warnings[0], "allowed by --allow-large-delta") {
		t.Fatalf("expected override warning, got %#v", allowed.Warnings)
	}
}

func TestEvaluateSafetyWarnsOnLargeFile(t *testing.T) {
	plan := New("upload")
	plan.Add(FileAction{User: "alice", Path: "big", Type: ActionUpdate, Bytes: 20})
	result := EvaluateSafety(plan, SafetyThresholds{WarnFileSize: 10, RefuseFileSize: 30, WarnTransferSize: 100, RefuseTransferSize: 200}, false)
	if result.Refused {
		t.Fatal("expected warning only")
	}
	if len(plan.Warnings) == 0 || !strings.Contains(plan.Warnings[0], "large individual file") {
		t.Fatalf("expected large file warning, got %#v", plan.Warnings)
	}
}
