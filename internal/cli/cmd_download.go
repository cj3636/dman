package cli

import (
	"context"
	"fmt"

	"git.tyss.io/cj3636/dman/internal/fsio"
	"git.tyss.io/cj3636/dman/internal/opplan"
	"git.tyss.io/cj3636/dman/internal/transfer"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
)

var downloadDryRun bool
var downloadVerbose bool
var downloadJSON bool
var downloadAllowLargeDelta bool

func init() {
	downloadCmd.Flags().BoolVar(&downloadDryRun, "dry-run", false, "show the download operation plan without writing files")
	downloadCmd.Flags().BoolVar(&downloadVerbose, "verbose", false, "show per-file download plan details with --dry-run")
	downloadCmd.Flags().BoolVar(&downloadJSON, "json", false, "output JSON dry-run plan")
	downloadCmd.Flags().BoolVar(&downloadAllowLargeDelta, "allow-large-delta", false, "allow download plans that exceed abnormal-delta refusal thresholds")
}

var downloadCmd = &cobra.Command{
	Use:   "download <user> <path>",
	Short: "Download specific file",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}
		user := args[0]
		rel := filepath.Clean(args[1])
		u, ok := c.Users[user]
		if !ok {
			return fmt.Errorf("unknown user: %s", user)
		}
		abs := filepath.Join(u.Home, rel)
		plan := opplan.New("download")
		plan.Add(opplan.FileAction{User: user, Path: filepath.ToSlash(rel), Type: opplan.ActionUpdate})
		safety := opplan.EvaluateSafety(plan, c.DeltaSafety, downloadAllowLargeDelta)
		if downloadDryRun {
			if err := opplan.Write(cmd.OutOrStdout(), plan, opplan.OutputOptions{JSON: downloadJSON, Verbose: downloadVerbose}); err != nil {
				return err
			}
			if safety.Refused {
				return fmt.Errorf("download plan refused by abnormal-delta safety checks")
			}
			return nil
		}
		if safety.Refused {
			return fmt.Errorf("download refused by abnormal-delta safety checks; rerun with --dry-run --verbose or use --allow-large-delta")
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return err
		}
		client := transfer.New(c.ServerURL, c.AuthToken)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		rc, err := client.DownloadFile(ctx, user, filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		defer rc.Close()
		if err := fsio.AtomicWrite(abs, rc); err != nil {
			return err
		}
		fmt.Println("downloaded", user+":"+rel)
		return nil
	},
}
