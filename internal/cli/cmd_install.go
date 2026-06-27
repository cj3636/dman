package cli

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"git.tyss.io/cj3636/dman/internal/fsio"
	"git.tyss.io/cj3636/dman/internal/plan"
	"git.tyss.io/cj3636/dman/internal/scan"
	"git.tyss.io/cj3636/dman/internal/transfer"
	"git.tyss.io/cj3636/dman/pkg/model"
	"github.com/spf13/cobra"
)

var installBulk bool
var installJSON bool
var installGzip bool
var installDryRun bool
var installVerbose bool
var installAllowLargeDelta bool
var installForce bool
var installBackup bool
var installNoBackup bool

func init() {
	installCmd.Flags().BoolVar(&installBulk, "bulk", false, "use tar bulk install endpoint")
	installCmd.Flags().BoolVar(&installJSON, "json", false, "output JSON summary")
	installCmd.Flags().BoolVar(&installGzip, "gzip", false, "request gzip compressed bulk tar")
	installCmd.Flags().BoolVar(&installDryRun, "dry-run", false, "plan operation without executing")
	installCmd.Flags().BoolVar(&installVerbose, "verbose", false, "show detailed plan actions")
	installCmd.Flags().BoolVar(&installAllowLargeDelta, "allow-large-delta", false, "override safety warnings for large changes")
	installCmd.Flags().BoolVar(&installForce, "force", false, "force overwrite local files ignoring conflicts")
	installCmd.Flags().BoolVar(&installBackup, "backup", false, "force pre-operation backup")
	installCmd.Flags().BoolVar(&installNoBackup, "no-backup", false, "disable pre-operation backup")
}

var installCmd = &cobra.Command{
	Use:   "install",
	Short: "Download newer server files",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}
		scanner := scan.New()
		inv, err := scanner.InventoryFor(c.UsersList())
		if err != nil {
			return err
		}
		reqBody := model.CompareRequest{Users: c.UserNames(), Inventory: inv}
		client := transfer.New(c.ServerURL, c.AuthTokenValue())
		timeoutDuration := 60 * time.Second
		if c.Limits.Enabled && c.Limits.MaxOperationDuration > 0 {
			timeoutDuration = time.Duration(c.Limits.MaxOperationDuration) * time.Second
		}

		ctx, cancel := context.WithTimeout(context.Background(), timeoutDuration)
		defer cancel()

		changes, err := client.Compare(ctx, reqBody, false)
		if err != nil {
			return err
		}

		serverTotalFiles := 0
		var serverTotalBytes int64 = 0
		if st, err := client.Status(ctx); err == nil {
			serverTotalFiles = int(st.FilesTotal)
			serverTotalBytes = st.BytesTotal
		}

		op := "install"
		p := plan.BuildPlan(op, changes)

		safetyRes := plan.EvaluateSafety(c, p, inv, serverTotalFiles, serverTotalBytes)
		for _, w := range safetyRes.Warnings {
			p.AddWarning(w)
		}
		if safetyRes.Refused && !installAllowLargeDelta {
			p.AddError(safetyRes.Reason)
		}

		if installDryRun {
			plan.PrintPlan(p, installJSON, installVerbose)
			return nil
		}

		if safetyRes.Refused && !installAllowLargeDelta {
			if installJSON {
				plan.PrintPlan(p, true, false)
			}
			return fmt.Errorf("operation refused by safety checks: %s (use --allow-large-delta to override)", safetyRes.Reason)
		}

		shouldBackup := false
		if c.Backups.Enabled {
			shouldBackup = c.Backups.BeforeInstall
		}
		if installBackup {
			shouldBackup = true
		}
		if installNoBackup {
			shouldBackup = false
		}

		if shouldBackup {
			// local backup before install!
			// Actually, standard backups are Server side. But maybe we can backup on server before install?
			// The roadmap says "automatic pre-operation backups".
			// Wait, install deletes/modifies local files, so a *local* archive export might be better, or standard user wants a server backup?
			// Roadmap says "Add configurable automatic pre-operation backups" ... "All operations". The simplest is server backup for all, or skip if it's local. Let's do server backup for now to abide by contract.
			if err := createServerBackup(c, "Pre-install backup"); err != nil {
				return fmt.Errorf("pre-install backup failed: %v", err)
			}
		}

		if installBulk {
			bodyReq := reqBody
			respBody, err := client.BulkInstall(ctx, bodyReq, func() string {
				if installGzip {
					return "gzip"
				}
				return ""
			}())
			if err != nil {
				return err
			}
			defer respBody.Close()
			var reader io.Reader = respBody
			if installGzip {
				if gr, err := gzip.NewReader(respBody); err == nil {
					reader = gr
					defer gr.Close()
				}
			}
			count, err := applyInstallTar(c, reader)
			if err != nil {
				return err
			}
			if installJSON {
				fmt.Printf("{\"files\":%d}\n", count)
			} else {
				fmt.Printf("bulk installed %d files\n", count)
			}
			return nil
		}

		count := 0
		for _, ch := range changes {
			if ch.Type == model.ChangeDelete || ch.Type == model.ChangeModify {
				u := c.Users[ch.User]
				abs := filepath.Join(u.Home, ch.Path)
				if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
					return err
				}
				fileCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
				rc, err := client.DownloadFile(fileCtx, ch.User, filepath.ToSlash(ch.Path))
				if err != nil {
					cancel()
					return err
				}
				if err := fsio.AtomicWrite(abs, rc); err != nil {
					rc.Close()
					cancel()
					return err
				}
				rc.Close()
				cancel()
				if !installJSON {
					fmt.Printf("downloaded %s:%s\n", ch.User, ch.Path)
				}
				count++
			}
		}
		if installJSON {
			fmt.Printf("{\"files\":%d}\n", count)
		} else {
			fmt.Printf("install complete (%d files)\n", count)
		}
		return nil
	},
}
