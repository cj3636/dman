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

func init() {
	uploadCmd.Flags().BoolVar(&uploadDryRun, "dry-run", false, "plan operation without executing")
	uploadCmd.Flags().BoolVar(&uploadVerbose, "verbose", false, "show detailed plan actions")
	uploadCmd.Flags().BoolVar(&uploadJSON, "json", false, "output JSON summary")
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

		if uploadDryRun {
			plan.PrintPlan(p, uploadJSON, uploadVerbose)
			return nil
		}

		client := transfer.New(c.ServerURL, c.AuthToken)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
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
