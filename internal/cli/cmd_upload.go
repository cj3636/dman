package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"git.tyss.io/cj3636/dman/internal/opplan"
	"git.tyss.io/cj3636/dman/internal/transfer"
	"github.com/spf13/cobra"
)

var uploadDryRun bool
var uploadVerbose bool
var uploadJSON bool
var uploadAllowLargeDelta bool

func init() {
	uploadCmd.Flags().BoolVar(&uploadDryRun, "dry-run", false, "show the upload operation plan without uploading")
	uploadCmd.Flags().BoolVar(&uploadVerbose, "verbose", false, "show per-file upload plan details with --dry-run")
	uploadCmd.Flags().BoolVar(&uploadJSON, "json", false, "output JSON dry-run plan")
	uploadCmd.Flags().BoolVar(&uploadAllowLargeDelta, "allow-large-delta", false, "allow upload plans that exceed abnormal-delta refusal thresholds")
}

var uploadCmd = &cobra.Command{
	Use:   "upload <user> <path>",
	Short: "Upload specific file",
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
		fi, err := os.Stat(abs)
		if err != nil {
			return err
		}
		if fi.IsDir() {
			return fmt.Errorf("cannot upload directory: %s", rel)
		}
		plan := opplan.New("upload")
		plan.Add(opplan.FileAction{User: user, Path: filepath.ToSlash(rel), Type: opplan.ActionUpdate, Bytes: fi.Size()})
		safety := opplan.EvaluateSafety(plan, c.DeltaSafety, uploadAllowLargeDelta)
		if uploadDryRun {
			if err := opplan.Write(cmd.OutOrStdout(), plan, opplan.OutputOptions{JSON: uploadJSON, Verbose: uploadVerbose}); err != nil {
				return err
			}
			if safety.Refused {
				return fmt.Errorf("upload plan refused by abnormal-delta safety checks")
			}
			return nil
		}
		if safety.Refused {
			return fmt.Errorf("upload refused by abnormal-delta safety checks; rerun with --dry-run --verbose or use --allow-large-delta")
		}
		f, err := os.Open(abs)
		if err != nil {
			return err
		}
		defer f.Close()
		client := transfer.New(c.ServerURL, c.AuthToken)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := client.UploadFile(ctx, user, filepath.ToSlash(rel), f); err != nil {
			return err
		}
		fmt.Println("uploaded", user+":"+rel)
		return nil
	},
}
