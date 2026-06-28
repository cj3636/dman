package plan

import (
	"encoding/json"
	"fmt"
	"time"

	"git.tyss.io/cj3636/dman/pkg/model"
)

func BuildPlan(operation string, changes []model.Change) *model.OperationPlan {
	plan := &model.OperationPlan{
		ID:        fmt.Sprintf("plan-%d", time.Now().UnixNano()),
		Operation: operation,
		CreatedAt: time.Now(),
	}

	for _, ch := range changes {
		switch ch.Type {
		case model.ChangeAdd:
			if operation == "publish" {
				plan.FilesToCreate = append(plan.FilesToCreate, model.FileAction{
					User: ch.User,
					Path: ch.Path,
					Size: ch.Size,
					Hash: ch.Hash,
				})
				plan.BytesTransferred += ch.Size
			} else if operation == "install" {
				// local has it, server doesn't. Install doesn't do anything currently (unless prune is used)
			}
		case model.ChangeModify:
			if operation == "publish" {
				plan.FilesToUpdate = append(plan.FilesToUpdate, model.FileAction{
					User: ch.User,
					Path: ch.Path,
					Size: ch.Size,
					Hash: ch.Hash,
				})
				plan.BytesTransferred += ch.Size
			} else if operation == "install" {
				plan.FilesToUpdate = append(plan.FilesToUpdate, model.FileAction{
					User: ch.User,
					Path: ch.Path,
					Size: ch.ServerSize,
					Hash: ch.ServerHash,
				})
				plan.BytesTransferred += ch.ServerSize
			}
		case model.ChangeDelete:
			if operation == "publish" || operation == "publish+prune" || operation == "prune" {
				plan.FilesToDelete = append(plan.FilesToDelete, model.FileAction{
					User: ch.User,
					Path: ch.Path,
					Size: ch.ServerSize,
					Hash: ch.ServerHash,
				})
			} else if operation == "install" {
				plan.FilesToCreate = append(plan.FilesToCreate, model.FileAction{
					User: ch.User,
					Path: ch.Path,
					Size: ch.ServerSize,
					Hash: ch.ServerHash,
				})
				plan.BytesTransferred += ch.ServerSize
			}
		}
	}
	return plan
}

func PrintPlan(p *model.OperationPlan, jsonFormat bool, verbose bool) {
	if jsonFormat {
		b, _ := json.MarshalIndent(p, "", "  ")
		fmt.Println(string(b))
		return
	}

	fmt.Printf("Plan ID: %s (Operation: %s)\n", p.ID, p.Operation)
	fmt.Printf("Summary:\n")
	fmt.Printf("  Create:    %d files\n", len(p.FilesToCreate))
	fmt.Printf("  Update:    %d files\n", len(p.FilesToUpdate))
	fmt.Printf("  Delete:    %d files\n", len(p.FilesToDelete))
	fmt.Printf("  Unchanged: %d files\n", len(p.FilesUnchanged))
	fmt.Printf("  Transfer:  %d bytes\n", p.BytesTransferred)

	if len(p.Conflicts) > 0 {
		fmt.Printf("  Conflicts: %d\n", len(p.Conflicts))
	}
	if len(p.Warnings) > 0 {
		fmt.Printf("  Warnings:  %d\n", len(p.Warnings))
	}
	if len(p.Errors) > 0 {
		fmt.Printf("  Errors:    %d\n", len(p.Errors))
	}

	if verbose {
		if len(p.FilesToCreate) > 0 {
			fmt.Println("\nFiles to Create:")
			for _, f := range p.FilesToCreate {
				fmt.Printf("  + [%s] %s (%d bytes)\n", f.User, f.Path, f.Size)
			}
		}
		if len(p.FilesToUpdate) > 0 {
			fmt.Println("\nFiles to Update:")
			for _, f := range p.FilesToUpdate {
				fmt.Printf("  * [%s] %s (%d bytes)\n", f.User, f.Path, f.Size)
			}
		}
		if len(p.FilesToDelete) > 0 {
			fmt.Println("\nFiles to Delete:")
			for _, f := range p.FilesToDelete {
				fmt.Printf("  - [%s] %s\n", f.User, f.Path)
			}
		}
		if len(p.Conflicts) > 0 {
			fmt.Println("\nConflicts:")
			for _, c := range p.Conflicts {
				fmt.Printf("  ! [%s] %s: %s\n", c.User, c.Path, c.Reason)
			}
		}
		if len(p.Warnings) > 0 {
			fmt.Println("\nWarnings:")
			for _, w := range p.Warnings {
				fmt.Printf("  ! %s\n", w)
			}
		}
		if len(p.Errors) > 0 {
			fmt.Println("\nErrors:")
			for _, e := range p.Errors {
				fmt.Printf("  x %s\n", e)
			}
		}
	}
}
