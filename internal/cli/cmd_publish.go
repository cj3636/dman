package cli

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"git.tyss.io/cj3636/dman/internal/plan"
	"git.tyss.io/cj3636/dman/internal/scan"
	"git.tyss.io/cj3636/dman/internal/transfer"
	"git.tyss.io/cj3636/dman/pkg/model"
	"github.com/spf13/cobra"
)

var publishBulk bool
var publishPrune bool
var publishJSON bool
var publishGzip bool
var publishDryRun bool
var publishVerbose bool
var publishAllowLargeDelta bool
var publishBackup bool
var publishNoBackup bool

func init() {
	publishCmd.Flags().BoolVar(&publishBulk, "bulk", false, "use tar bulk publish endpoint")
	publishCmd.Flags().BoolVar(&publishPrune, "prune", false, "delete server files missing locally")
	publishCmd.Flags().BoolVar(&publishJSON, "json", false, "output JSON summary")
	publishCmd.Flags().BoolVar(&publishGzip, "gzip", false, "gzip compress bulk tar payload")
	publishCmd.Flags().BoolVar(&publishDryRun, "dry-run", false, "plan operation without executing")
	publishCmd.Flags().BoolVar(&publishVerbose, "verbose", false, "show detailed plan actions")
	publishCmd.Flags().BoolVar(&publishAllowLargeDelta, "allow-large-delta", false, "override safety warnings for large changes")
	publishCmd.Flags().BoolVar(&publishBackup, "backup", false, "force pre-operation backup")
	publishCmd.Flags().BoolVar(&publishNoBackup, "no-backup", false, "disable pre-operation backup")
}

var publishCmd = &cobra.Command{
	Use:   "publish",
	Short: "Upload changed files to server",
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

		timeoutDuration := 90 * time.Second
		if c.Limits.Enabled && c.Limits.MaxOperationDuration > 0 {
			timeoutDuration = time.Duration(c.Limits.MaxOperationDuration) * time.Second
		}

		rootCtx, rootCancel := context.WithTimeout(context.Background(), timeoutDuration)
		defer rootCancel()

		changes, err := client.Compare(rootCtx, reqBody, false)
		if err != nil {
			return err
		}

		op := "publish"
		if publishPrune {
			op = "publish+prune"
		}

		p := plan.BuildPlan(op, changes)

		safetyRes := plan.EvaluateSafety(c, p, inv, 0, 0)
		for _, w := range safetyRes.Warnings {
			p.AddWarning(w)
		}
		if safetyRes.Refused && !publishAllowLargeDelta {
			p.AddError(safetyRes.Reason)
		}

		if publishDryRun {
			plan.PrintPlan(p, publishJSON, publishVerbose)
			return nil
		}

		if safetyRes.Refused && !publishAllowLargeDelta {
			if publishJSON {
				plan.PrintPlan(p, true, false)
			}
			return fmt.Errorf("operation refused by safety checks: %s (use --allow-large-delta to override)", safetyRes.Reason)
		}

		shouldBackup := false
		if c.Backups.Enabled {
			if publishPrune {
				shouldBackup = c.Backups.BeforePrune || c.Backups.BeforePublish
			} else {
				shouldBackup = c.Backups.BeforePublish
			}
		}
		if publishBackup {
			shouldBackup = true
		}
		if publishNoBackup {
			shouldBackup = false
		}

		if shouldBackup {
			if err := createServerBackup(c, "Pre-publish backup"); err != nil {
				return fmt.Errorf("pre-publish backup failed: %v", err)
			}
		}

		// execution
		if publishBulk {
			resultCh := make(chan struct {
				count int
				err   error
			}, 1)
			pr, pw := io.Pipe()
			enc := ""
			if publishGzip {
				enc = "gzip"
			}
			go func(enc string) {
				var w io.Writer = pw
				var gw *gzip.Writer
				if enc == "gzip" {
					gw = gzip.NewWriter(pw)
					w = gw
				}
				cnt, err := transfer.BuildPublishTar(c, changes, w)
				if gw != nil {
					gw.Close()
				}
				pw.CloseWithError(err)
				resultCh <- struct {
					count int
					err   error
				}{cnt, err}
			}(enc)
			pubErr := client.BulkPublish(rootCtx, pr, enc)
			res := <-resultCh
			if res.err != nil {
				return res.err
			}
			if pubErr != nil {
				return pubErr
			}
			if publishPrune {
				if _, err := client.Prune(rootCtx, changes); err != nil {
					return err
				}
			}
			if publishJSON {
				fmt.Printf("{\"files\":%d}\n", res.count)
			} else {
				fmt.Printf("bulk published %d files (stream)\n", res.count)
			}
			return nil
		}
		count := 0
		for _, ch := range changes {
			if ch.Type == model.ChangeAdd || ch.Type == model.ChangeModify {
				u := c.Users[ch.User]
				abs := filepath.Join(u.Home, ch.Path)
				fi, err := os.Stat(abs)
				if err != nil || fi.IsDir() {
					continue
				}
				f, err := os.Open(abs)
				if err != nil {
					return err
				}
				fileCtx, cancel := context.WithTimeout(rootCtx, 30*time.Second)
				err = client.UploadFile(fileCtx, ch.User, filepath.ToSlash(ch.Path), f)
				cancel()
				f.Close()
				if err != nil {
					return err
				}
				if !publishJSON {
					fmt.Printf("uploaded %s:%s\n", ch.User, ch.Path)
				}
				count++
			}
		}
		if publishPrune {
			if _, err := client.Prune(rootCtx, changes); err != nil {
				return err
			}
		}
		if publishJSON {
			fmt.Printf("{\"files\":%d}\n", count)
		} else {
			fmt.Printf("publish complete (%d files)\n", count)
		}
		return nil
	},
}

func legacyPrunePayload(changes []model.Change) []byte {
	var dels []map[string]string
	for _, ch := range changes {
		if ch.Type == model.ChangeDelete {
			dels = append(dels, map[string]string{"user": ch.User, "path": ch.Path})
		}
	}
	b, _ := json.Marshal(map[string]any{"deletes": dels})
	return b
}
