package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"git.tyss.io/cj3636/dman/internal/plan"
	"git.tyss.io/cj3636/dman/internal/transfer"
	"git.tyss.io/cj3636/dman/pkg/model"
	"github.com/spf13/cobra"
)

var uploadDryRun bool
var uploadVerbose bool
var uploadJSON bool
var uploadAllowLargeDelta bool

func init() {
	uploadCmd.Flags().BoolVar(&uploadDryRun, "dry-run", false, "plan operation without executing")
	uploadCmd.Flags().BoolVar(&uploadVerbose, "verbose", false, "show detailed plan actions")
	uploadCmd.Flags().BoolVar(&uploadJSON, "json", false, "output JSON summary")
	uploadCmd.Flags().BoolVar(&uploadAllowLargeDelta, "allow-large-delta", false, "override safety warnings for large changes")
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
		f, err := os.Open(abs)
		if err != nil {
			return err
		}
		defer f.Close()

		fi, err := f.Stat()
		if err != nil {
			return err
		}

		p := plan.BuildPlan("upload", []model.Change{})
		p.FilesToUpdate = append(p.FilesToUpdate, model.FileAction{
			User: user,
			Path: filepath.ToSlash(rel),
			Size: fi.Size(),
		})
		p.BytesTransferred += fi.Size()

		safetyRes := plan.EvaluateSafety(c, p, nil, 0, 0)
		for _, w := range safetyRes.Warnings {
			p.AddWarning(w)
		}
		if safetyRes.Refused && !uploadAllowLargeDelta {
			p.AddError(safetyRes.Reason)
		}

		if uploadDryRun {
			plan.PrintPlan(p, uploadJSON, uploadVerbose)
			return nil
		}

		if safetyRes.Refused && !uploadAllowLargeDelta {
			if uploadJSON {
				plan.PrintPlan(p, true, false)
			}
			return fmt.Errorf("operation refused by safety checks: %s (use --allow-large-delta to override)", safetyRes.Reason)
		}

		client := transfer.New(c.ServerURL, c.AuthTokenValue())

		timeoutDuration := 30 * time.Second
		if c.Limits.Enabled && c.Limits.MaxOperationDuration > 0 {
			timeoutDuration = time.Duration(c.Limits.MaxOperationDuration) * time.Second
		}

		ctx, cancel := context.WithTimeout(context.Background(), timeoutDuration)
		defer cancel()
		if err := client.UploadFile(ctx, user, filepath.ToSlash(rel), f); err != nil {
			return err
		}

		if uploadJSON {
			fmt.Printf("{\"files\":1}\n")
		} else {
			fmt.Println("uploaded", user+":"+rel)
		}
		return nil
	},
}
