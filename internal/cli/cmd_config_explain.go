package cli

import (
	"fmt"

	"git.tyss.io/cj3636/dman/internal/config"
	"github.com/spf13/cobra"
)

var configExplainCmd = &cobra.Command{
	Use:   "explain",
	Short: "Explain configuration resolution",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}

		physical, logical, activeTags := config.ResolveHost(c.Client, c.Hosts)

		fmt.Printf("Physical Hostname: %s\n", physical)
		fmt.Printf("Logical Host:      %s\n", logical)
		fmt.Printf("Active Tags:       %v\n", activeTags)
		fmt.Println("\nEffective Users:")

		for _, uSpec := range c.UsersList() {
			fmt.Printf("  %s:\n", uSpec.Name)
			fmt.Printf("    Home: %s\n", uSpec.Home)

			userCfg := c.Users[uSpec.Name]

			fmt.Println("    Included Paths:")
			for _, entry := range userCfg.Track {
				if entry.Tags.Evaluate(activeTags) {
					desc := ""
					if len(entry.Tags.All) > 0 || len(entry.Tags.Any) > 0 {
						desc = fmt.Sprintf(" (tags matched: ANY %v ALL %v)", entry.Tags.Any, entry.Tags.All)
					}
					fmt.Printf("      + %s%s\n", entry.Path, desc)
				} else {
					desc := fmt.Sprintf(" (tags failed: ANY %v ALL %v)", entry.Tags.Any, entry.Tags.All)
					fmt.Printf("      - %s%s\n", entry.Path, desc)
				}
			}

			if len(userCfg.Track) == 0 {
				fmt.Println("    Inherited Paths (from Global Track):")
				for _, entry := range c.GlobalTrack {
					if entry.Tags.Evaluate(activeTags) {
						desc := ""
						if len(entry.Tags.All) > 0 || len(entry.Tags.Any) > 0 {
							desc = fmt.Sprintf(" (tags matched: ANY %v ALL %v)", entry.Tags.Any, entry.Tags.All)
						}
						fmt.Printf("      + %s%s\n", entry.Path, desc)
					} else {
						desc := fmt.Sprintf(" (tags failed: ANY %v ALL %v)", entry.Tags.Any, entry.Tags.All)
						fmt.Printf("      - %s%s\n", entry.Path, desc)
					}
				}
			}
			fmt.Println()
		}

		return nil
	},
}

func init() {
	configCmd.AddCommand(configExplainCmd)
}
