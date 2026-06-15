package opplan

import (
	"encoding/json"
	"testing"

	"git.tyss.io/cj3636/dman/pkg/model"
)

func TestFromChangesClassifiesActionsAndTotals(t *testing.T) {
	plan := FromChanges("publish", []model.Change{
		{User: "alice", Path: ".bashrc", Type: model.ChangeAdd},
		{User: "alice", Path: ".vimrc", Type: model.ChangeModify},
		{User: "alice", Path: ".old", Type: model.ChangeDelete},
		{User: "alice", Path: ".same", Type: model.ChangeSame},
	}, map[string]int64{
		"alice/.bashrc": 10,
		"alice/.vimrc":  20,
		"alice/.same":   30,
	})

	if got := len(plan.Creates); got != 1 {
		t.Fatalf("creates=%d", got)
	}
	if got := len(plan.Updates); got != 1 {
		t.Fatalf("updates=%d", got)
	}
	if got := len(plan.Deletes); got != 1 {
		t.Fatalf("deletes=%d", got)
	}
	if got := len(plan.Unchanged); got != 1 {
		t.Fatalf("unchanged=%d", got)
	}
	if plan.BytesTransferred != 30 {
		t.Fatalf("bytes transferred=%d", plan.BytesTransferred)
	}
	if plan.TotalResultingSize != 60 {
		t.Fatalf("resulting size=%d", plan.TotalResultingSize)
	}
}

func TestPlanJSONIncludesRequiredSections(t *testing.T) {
	plan := New("restore")
	plan.Add(FileAction{User: "root", Path: ".profile", Type: ActionCreate, Bytes: 5})
	plan.Backups = append(plan.Backups, BackupAction{Description: "pre-restore", Required: true})
	plan.Warnings = append(plan.Warnings, "warning")
	plan.Errors = append(plan.Errors, "error")
	b, err := plan.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"operation", "creates", "bytes_transferred", "total_resulting_size", "backups", "warnings", "errors"} {
		if _, ok := out[key]; !ok {
			t.Fatalf("missing json key %s in %s", key, string(b))
		}
	}
}
