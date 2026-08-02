package syncer

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"git.tyss.io/cj3636/dman/internal/config"
	"git.tyss.io/cj3636/dman/internal/plan"
	"git.tyss.io/cj3636/dman/internal/transfer"
)

func TestValidatePruneSafetyRequiresExplicitEmptySourceApproval(t *testing.T) {
	state := pruneTestState("destination-only")
	tests := []struct {
		name      string
		direction plan.Direction
		local     []plan.Item
		remote    []plan.Item
	}{
		{
			name:      "publish",
			direction: plan.Publish,
			remote:    []plan.Item{{User: "alice", Path: "file", State: state}},
		},
		{
			name:      "install",
			direction: plan.Install,
			local:     []plan.Item{{User: "alice", Path: "file", State: state}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			operation, err := plan.Build(test.direction, true, test.local, test.remote)
			if err != nil {
				t.Fatal(err)
			}
			if operation.Summary().Deletes != 1 {
				t.Fatalf("delete count = %d", operation.Summary().Deletes)
			}
			if err := ValidatePruneSafety(operation, false); err == nil {
				t.Fatal("empty-source prune was accepted without explicit approval")
			}
			if err := ValidatePruneSafety(operation, true); err != nil {
				t.Fatalf("explicit empty-source prune approval: %v", err)
			}
		})
	}
}

func TestValidatePlanUsesExactEncodedArchiveSize(t *testing.T) {
	state := pruneTestState("x")
	operation, err := plan.Build(plan.Publish, false,
		[]plan.Item{{User: "alice", Path: "file", State: state}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	engine := &Engine{cfg: &config.Config{
		MaxFileSize:      state.Size,
		MaxOperationSize: transfer.MinCanonicalOperationSize,
		Users: map[string]config.User{
			"alice": {Home: t.TempDir(), Paths: []string{"file"}},
		},
	}}
	if err := engine.validatePlan(operation); err == nil || !strings.Contains(err.Error(), "encoded archive size") {
		t.Fatalf("validatePlan() error = %v, want exact envelope limit error", err)
	}
}

func pruneTestState(content string) plan.FileState {
	digest := sha256.Sum256([]byte(content))
	return plan.FileState{
		Size:   int64(len(content)),
		SHA256: hex.EncodeToString(digest[:]),
		Mode:   0o600,
	}
}
