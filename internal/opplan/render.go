package opplan

import (
	"encoding/json"
	"fmt"
	"io"
)

type OutputOptions struct {
	JSON    bool
	Verbose bool
}

func Write(w io.Writer, plan *Plan, opts OutputOptions) error {
	if opts.JSON {
		b, err := json.MarshalIndent(plan, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, string(b))
		return err
	}
	fmt.Fprintf(w, "%s plan: create=%d update=%d delete=%d unchanged=%d conflicts=%d blocked=%d bytes=%d resulting_size=%d warnings=%d errors=%d\n",
		plan.Operation, len(plan.Creates), len(plan.Updates), len(plan.Deletes), len(plan.Unchanged), len(plan.Conflicts), len(plan.Blocked), plan.BytesTransferred, plan.TotalResultingSize, len(plan.Warnings), len(plan.Errors))
	if !opts.Verbose {
		return nil
	}
	writeActions := func(label string, actions []FileAction) {
		for _, action := range actions {
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\n", label, action.User, action.Path, action.Bytes)
		}
	}
	writeActions("create", plan.Creates)
	writeActions("update", plan.Updates)
	writeActions("delete", plan.Deletes)
	writeActions("unchanged", plan.Unchanged)
	writeActions("conflict", plan.Conflicts)
	writeActions("blocked", plan.Blocked)
	for _, backup := range plan.Backups {
		fmt.Fprintf(w, "backup\t%t\t%s\n", backup.Required, backup.Description)
	}
	for _, warning := range plan.Warnings {
		fmt.Fprintf(w, "warning\t%s\n", warning)
	}
	for _, planErr := range plan.Errors {
		fmt.Fprintf(w, "error\t%s\n", planErr)
	}
	return nil
}
