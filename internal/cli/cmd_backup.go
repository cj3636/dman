package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"

	"git.tyss.io/cj3636/dman/internal/plan"
	"git.tyss.io/cj3636/dman/pkg/model"
	"github.com/spf13/cobra"
)

var backupCmd = &cobra.Command{
	Use:   "backup",
	Short: "Backup management",
}

var backupListCmd = &cobra.Command{
	Use:   "list",
	Short: "List server backups",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}

		req, _ := http.NewRequest("GET", c.ServerURL+"/backups", nil)
		if c.AuthToken != "" {
			req.Header.Set("Authorization", "Bearer "+c.AuthToken)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("failed: %d", resp.StatusCode)
		}

		var list model.BackupList
		if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
			return err
		}

		fmt.Printf("Backups (%d):\n", len(list.Backups))
		for _, b := range list.Backups {
			fmt.Printf(" - ID: %s | Created: %s | %d files, %d bytes", b.ID, b.CreatedAt.Format("2006-01-02 15:04:05"), b.TotalFiles, b.TotalBytes)
			if b.Description != "" {
				fmt.Printf(" | Desc: %s", b.Description)
			}
			fmt.Println()
		}
		return nil
	},
}

var backupCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a new server backup",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}

		body := []byte(`{"description": "Manual backup from CLI"}`)
		req, _ := http.NewRequest("POST", c.ServerURL+"/backups", bytes.NewReader(body))
		if c.AuthToken != "" {
			req.Header.Set("Authorization", "Bearer "+c.AuthToken)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("failed: %d", resp.StatusCode)
		}

		var b model.Backup
		if err := json.NewDecoder(resp.Body).Decode(&b); err != nil {
			return err
		}

		fmt.Printf("Backup created: %s (%d files, %d bytes)\n", b.ID, b.TotalFiles, b.TotalBytes)
		return nil
	},
}

var backupDeleteCmd = &cobra.Command{
	Use:   "delete <id>",
	Short: "Delete a backup",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}

		url := c.ServerURL + "/backups/" + args[0]
		force, _ := cmd.Flags().GetBool("force")
		if force {
			url += "?force=1"
		}

		req, _ := http.NewRequest("DELETE", url, nil)
		if c.AuthToken != "" {
			req.Header.Set("Authorization", "Bearer "+c.AuthToken)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("failed: %d", resp.StatusCode)
		}

		fmt.Printf("Backup %s deleted\n", args[0])
		return nil
	},
}

var backupInspectCmd = &cobra.Command{
	Use:   "inspect <id>",
	Short: "Inspect a backup",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}

		req, _ := http.NewRequest("GET", c.ServerURL+"/backups/"+args[0], nil)
		if c.AuthToken != "" {
			req.Header.Set("Authorization", "Bearer "+c.AuthToken)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("failed: %d", resp.StatusCode)
		}

		var b model.Backup
		if err := json.NewDecoder(resp.Body).Decode(&b); err != nil {
			return err
		}

		fmt.Printf("ID: %s\n", b.ID)
		fmt.Printf("Created: %s\n", b.CreatedAt)
		fmt.Printf("Files: %d\n", b.TotalFiles)
		fmt.Printf("Bytes: %d\n", b.TotalBytes)
		fmt.Printf("Manifest:\n")
		for _, f := range b.Manifest {
			fmt.Printf("  - [%s] %s (%d bytes, %s)\n", f.User, f.Path, f.Size, f.Hash)
		}
		return nil
	},
}

var backupPruneCmd = &cobra.Command{
	Use:   "prune",
	Short: "Prune old backups",
	RunE: func(cmd *cobra.Command, args []string) error {
		fmt.Println("Not implemented yet")
		return nil
	},
}

func init() {
	backupDeleteCmd.Flags().Bool("force", false, "Force delete final backup")
	backupRestoreCmd.Flags().Bool("dry-run", false, "Plan operation without executing")
	backupRestoreCmd.Flags().Bool("verbose", false, "Show detailed actions")
	backupRestoreCmd.Flags().Bool("no-backup", false, "Disable pre-restore backup")
	backupCmd.AddCommand(backupListCmd, backupCreateCmd, backupDeleteCmd, backupInspectCmd, backupPruneCmd, backupRestoreCmd)
}

var backupRestoreCmd = &cobra.Command{
	Use:   "restore <id>",
	Short: "Restore server state from a backup",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}

		dryRun, _ := cmd.Flags().GetBool("dry-run")
		verbose, _ := cmd.Flags().GetBool("verbose")
		noBackup, _ := cmd.Flags().GetBool("no-backup")

		id := args[0]

		reqBody := fmt.Sprintf(`{"dry_run": %v, "pre_backup": %v}`, dryRun, !noBackup)
		req, _ := http.NewRequest("POST", c.ServerURL+"/backups/"+id+"/restore", bytes.NewReader([]byte(reqBody)))
		req.Header.Set("Content-Type", "application/json")
		if c.AuthToken != "" {
			req.Header.Set("Authorization", "Bearer "+c.AuthToken)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("failed: %d", resp.StatusCode)
		}

		var p model.OperationPlan
		if err := json.NewDecoder(resp.Body).Decode(&p); err != nil {
			return err
		}

		plan.PrintPlan(&p, false, verbose)

		if !dryRun {
			fmt.Printf("Restore of %s completed successfully.\n", id)
		}
		return nil
	},
}
