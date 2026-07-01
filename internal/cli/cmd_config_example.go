package cli

import (
	"fmt"

	"git.tyss.io/cj3636/dman/internal/config"
	"github.com/spf13/cobra"
)

var configExampleCmd = &cobra.Command{
	Use:   "example",
	Short: "Print a complete commented example configuration",
	RunE: func(cmd *cobra.Command, args []string) error {
		out, err := config.ExampleYAML()
		if err != nil {
			return err
		}
		_, err = fmt.Fprint(cmd.OutOrStdout(), string(out))
		return err
	},
}

func init() {
	configCmd.AddCommand(configExampleCmd)
}
