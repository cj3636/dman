package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"git.tyss.io/cj3636/dman/internal/fsio"
	"git.tyss.io/cj3636/dman/internal/plan"
	"git.tyss.io/cj3636/dman/internal/transfer"
	"git.tyss.io/cj3636/dman/pkg/model"
	"github.com/spf13/cobra"
)

var downloadDryRun bool
var downloadVerbose bool
var downloadJSON bool

func init() {
	downloadCmd.Flags().BoolVar(&downloadDryRun, "dry-run", false, "plan operation without executing")
	downloadCmd.Flags().BoolVar(&downloadVerbose, "verbose", false, "show detailed plan actions")
	downloadCmd.Flags().BoolVar(&downloadJSON, "json", false, "output JSON summary")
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

		p := plan.BuildPlan("download", []model.Change{})
		p.FilesToUpdate = append(p.FilesToUpdate, model.FileAction{
			User: user,
			Path: filepath.ToSlash(rel),
		})

		if downloadDryRun {
			plan.PrintPlan(p, downloadJSON, downloadVerbose)
			return nil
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

		if downloadJSON {
			fmt.Printf("{\"files\":1}\n")
		} else {
			fmt.Println("downloaded", user+":"+rel)
		}
		return nil
	},
}
