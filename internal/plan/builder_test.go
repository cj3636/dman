package plan

import (
	"testing"

	"git.tyss.io/cj3636/dman/pkg/model"
)

func TestBuildPlanPublishPruneIncludesUploadsDeletesAndTotals(t *testing.T) {
	p := BuildPlan("publish+prune", []model.Change{
		{User: "alice", Path: ".new", Type: model.ChangeAdd, Size: 10, Hash: "new"},
		{User: "alice", Path: ".changed", Type: model.ChangeModify, Size: 20, Hash: "changed", ServerSize: 15},
		{User: "alice", Path: ".old", Type: model.ChangeDelete, ServerSize: 30, ServerHash: "old"},
		{User: "alice", Path: ".same", Type: model.ChangeSame, Size: 40, Hash: "same", ServerSize: 40, ServerHash: "same"},
	})

	if got := len(p.FilesToCreate); got != 1 {
		t.Fatalf("FilesToCreate=%d, want 1", got)
	}
	if got := len(p.FilesToUpdate); got != 1 {
		t.Fatalf("FilesToUpdate=%d, want 1", got)
	}
	if got := len(p.FilesToDelete); got != 1 {
		t.Fatalf("FilesToDelete=%d, want 1", got)
	}
	if got := len(p.FilesUnchanged); got != 1 {
		t.Fatalf("FilesUnchanged=%d, want 1", got)
	}
	if p.BytesTransferred != 30 {
		t.Fatalf("BytesTransferred=%d, want 30", p.BytesTransferred)
	}
	if p.TotalResultingSize != 70 {
		t.Fatalf("TotalResultingSize=%d, want 70", p.TotalResultingSize)
	}
}

func TestBuildPlanInstallUsesServerMetadata(t *testing.T) {
	p := BuildPlan("install", []model.Change{
		{User: "root", Path: ".changed", Type: model.ChangeModify, Size: 10, Hash: "local", ServerSize: 20, ServerHash: "remote"},
		{User: "root", Path: ".missing", Type: model.ChangeDelete, ServerSize: 30, ServerHash: "missing"},
		{User: "root", Path: ".same", Type: model.ChangeSame, Size: 40, Hash: "local-same", ServerSize: 40, ServerHash: "remote-same"},
	})

	if got := p.FilesToUpdate[0]; got.Size != 20 || got.Hash != "remote" {
		t.Fatalf("update=%+v, want server metadata", got)
	}
	if got := p.FilesToCreate[0]; got.Size != 30 || got.Hash != "missing" {
		t.Fatalf("create=%+v, want server metadata", got)
	}
	if got := p.FilesUnchanged[0]; got.Size != 40 || got.Hash != "remote-same" {
		t.Fatalf("unchanged=%+v, want server metadata", got)
	}
	if p.BytesTransferred != 50 {
		t.Fatalf("BytesTransferred=%d, want 50", p.BytesTransferred)
	}
	if p.TotalResultingSize != 90 {
		t.Fatalf("TotalResultingSize=%d, want 90", p.TotalResultingSize)
	}
}

func TestBuildPlanPublishWithoutPruneDoesNotDelete(t *testing.T) {
	p := BuildPlan("publish", []model.Change{
		{User: "alice", Path: ".remote-only", Type: model.ChangeDelete, ServerSize: 10},
	})
	if len(p.FilesToDelete) != 0 {
		t.Fatalf("FilesToDelete=%d, want 0", len(p.FilesToDelete))
	}
}
