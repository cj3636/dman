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
	"git.tyss.io/cj3636/dman/internal/opplan"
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

func init() {
	installCmd.Flags().BoolVar(&installBulk, "bulk", false, "use tar bulk install endpoint")
	installCmd.Flags().BoolVar(&installJSON, "json", false, "output JSON summary")
	installCmd.Flags().BoolVar(&installGzip, "gzip", false, "request gzip compressed bulk tar")
	installCmd.Flags().BoolVar(&installDryRun, "dry-run", false, "show the install operation plan without writing files")
	installCmd.Flags().BoolVar(&installVerbose, "verbose", false, "show per-file install plan details with --dry-run")
	installCmd.Flags().BoolVar(&installAllowLargeDelta, "allow-large-delta", false, "allow install plans that exceed abnormal-delta refusal thresholds")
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
		client := transfer.New(c.ServerURL, c.AuthToken)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if installDryRun {
			changes, err := client.Compare(ctx, reqBody, true)
			if err != nil {
				return err
			}
			plan := opplan.FromChanges("install", changes, nil)
			safety := opplan.EvaluateSafety(plan, c.DeltaSafety, installAllowLargeDelta)
			if err := opplan.Write(cmd.OutOrStdout(), plan, opplan.OutputOptions{JSON: installJSON, Verbose: installVerbose}); err != nil {
				return err
			}
			if safety.Refused {
				return fmt.Errorf("install plan refused by abnormal-delta safety checks")
			}
			return nil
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
		changes, err := client.Compare(ctx, reqBody, true)
		if err != nil {
			return err
		}
		plan := opplan.FromChanges("install", changes, nil)
		if safety := opplan.EvaluateSafety(plan, c.DeltaSafety, installAllowLargeDelta); safety.Refused {
			return fmt.Errorf("install refused by abnormal-delta safety checks; rerun with --dry-run --verbose or use --allow-large-delta")
		}
		count := 0
		for _, action := range plan.MutatingActions() {
			if action.Type == opplan.ActionDelete || action.Type == opplan.ActionUpdate {
				ch := model.Change{User: action.User, Path: action.Path}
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
