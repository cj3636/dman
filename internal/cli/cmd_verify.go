package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"

	"git.tyss.io/cj3636/dman/pkg/model"
	"github.com/spf13/cobra"
)

var verifyDryRun bool
var verifyVerbose bool
var verifyJSON bool
var verifyQuick bool
var verifyFull bool
var verifyRepair bool

var verifyCmd = &cobra.Command{
	Use:   "verify",
	Short: "Verify server-side stored data integrity",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}

		level := "full"
		if verifyQuick {
			level = "quick"
		}

		reqBody := model.VerifyRequest{
			Level:  level,
			Target: "all",
			Repair: verifyRepair,
			DryRun: verifyDryRun,
		}

		b, _ := json.Marshal(reqBody)
		req, _ := http.NewRequest("POST", c.ServerURL+"/verify", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if c.AuthToken != "" {
			req.Header.Set("Authorization", "Bearer "+c.AuthToken)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("failed: %d", resp.StatusCode)
		}

		var res model.VerifyResult
		if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
			return err
		}

		if verifyJSON {
			jb, _ := json.MarshalIndent(res, "", "  ")
			fmt.Println(string(jb))
			return nil
		}

		fmt.Printf("Checked: %d files\n", res.TotalChecked)
		fmt.Printf("Valid:   %d\n", res.Valid)
		fmt.Printf("Invalid: %d\n", res.Invalid)

		if len(res.Warnings) > 0 {
			fmt.Println("\nWarnings:")
			for _, w := range res.Warnings {
				fmt.Printf(" - %s\n", w)
			}
		}
		if len(res.Errors) > 0 {
			fmt.Println("\nErrors:")
			for _, e := range res.Errors {
				fmt.Printf(" - %s\n", e)
			}
		}

		if res.Invalid > 0 && res.Repaired == 0 {
			return fmt.Errorf("verification revealed invalid files")
		}

		return nil
	},
}

func init() {
	verifyCmd.Flags().BoolVar(&verifyQuick, "quick", false, "quick validation without loading full data")
	verifyCmd.Flags().BoolVar(&verifyFull, "full", true, "full data validation")
	verifyCmd.Flags().BoolVar(&verifyRepair, "repair", false, "attempt to repair issues")
	verifyCmd.Flags().BoolVar(&verifyDryRun, "dry-run", false, "simulate repair")
	verifyCmd.Flags().BoolVar(&verifyVerbose, "verbose", false, "show detailed output")
	verifyCmd.Flags().BoolVar(&verifyJSON, "json", false, "json output")

	rootCmd.AddCommand(verifyCmd)
}
