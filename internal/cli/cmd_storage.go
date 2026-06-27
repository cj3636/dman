package cli

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"git.tyss.io/cj3636/dman/internal/config"
	"git.tyss.io/cj3636/dman/internal/storage"
	"github.com/spf13/cobra"
)

const storageRoot = "data"

var storageCmd = &cobra.Command{
	Use:   "storage",
	Short: "Manage local server storage backends",
}

var storageMigrateCmd = &cobra.Command{
	Use:   "migrate <from> <to>",
	Short: "Copy storage data between flatfile and MariaDB modes",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}
		from := normalizeStorageMode(args[0])
		to := normalizeStorageMode(args[1])
		if !validMigration(from, to) {
			return fmt.Errorf("unsupported migration %s -> %s", from, to)
		}
		dryRun, _ := cmd.Flags().GetBool("dry-run")
		noBackup, _ := cmd.Flags().GetBool("no-backup")
		src, err := backendForMode(c, from)
		if err != nil {
			return err
		}
		dst, err := backendForMode(c, to)
		if err != nil {
			return err
		}
		files, err := src.List()
		if err != nil {
			return err
		}
		if dryRun {
			fmt.Fprintf(cmd.OutOrStdout(), "would migrate %d file(s) from %s to %s\n", len(files), from, to)
			return nil
		}
		if !noBackup {
			dir := filepath.Join(storageRoot, "storage-backups", time.Now().UTC().Format("20060102T150405Z")+"-"+from)
			if _, err := storage.ExportBackendFlatfile(src, dir, nil); err != nil {
				return fmt.Errorf("create pre-migration backup export: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "pre-migration export: %s\n", dir)
		}
		report, err := storage.CopyBackend(src, dst, nil)
		if err != nil {
			return err
		}
		verify, err := storage.VerifyBackends(src, dst, nil)
		if err != nil {
			return err
		}
		if !verifyOK(verify) {
			return fmt.Errorf("migration verification failed: missing=%d changed=%d extra=%d", len(verify.Missing), len(verify.Changed), len(verify.Extra))
		}
		setStorageMode(c, to)
		if err := config.Save(c, cfgPath); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "migrated %d file(s), %d byte(s); storage.mode=%s\n", report.Files, report.Bytes, to)
		return nil
	},
}

var storageEnableMariaBackupCmd = &cobra.Command{
	Use:   "enable-mariadb-backup",
	Short: "Enable flat-file primary storage with MariaDB backup writes",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}
		primary, err := backendForMode(c, "flatfile")
		if err != nil {
			return err
		}
		mirror, err := backendForMode(c, "mariadb-primary")
		if err != nil {
			return err
		}
		report, err := storage.CopyBackend(primary, mirror, nil)
		if err != nil {
			return err
		}
		verify, err := storage.VerifyBackends(primary, mirror, nil)
		if err != nil {
			return err
		}
		if !verifyOK(verify) {
			return fmt.Errorf("MariaDB backup verification failed: missing=%d changed=%d extra=%d", len(verify.Missing), len(verify.Changed), len(verify.Extra))
		}
		setStorageMode(c, "flatfile-with-mariadb-backup")
		if err := config.Save(c, cfgPath); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "enabled MariaDB backup mode after syncing %d file(s)\n", report.Files)
		return nil
	},
}

var storageDisableMariaBackupCmd = &cobra.Command{
	Use:   "disable-mariadb-backup",
	Short: "Return to flat-file primary storage only",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}
		setStorageMode(c, "flatfile")
		if err := config.Save(c, cfgPath); err != nil {
			return err
		}
		fmt.Fprintln(cmd.OutOrStdout(), "storage.mode=flatfile")
		return nil
	},
}

var storageStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show storage mode and synchronization status",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}
		mode := normalizeStorageMode(c.StorageDriver)
		fmt.Fprintf(cmd.OutOrStdout(), "mode: %s\n", mode)
		if mode == "flatfile-with-mariadb-backup" {
			verify, err := verifyFlatfileMaria(c)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "backup_sync: %s\n", syncState(verify))
			fmt.Fprintf(cmd.OutOrStdout(), "compared: %d missing: %d changed: %d extra: %d\n", verify.Compared, len(verify.Missing), len(verify.Changed), len(verify.Extra))
		}
		return nil
	},
}

var storageVerifyCmd = &cobra.Command{
	Use:   "verify",
	Short: "Verify storage hashes and MariaDB backup synchronization",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}
		mode := normalizeStorageMode(c.StorageDriver)
		var report storage.VerifyReport
		if mode == "flatfile-with-mariadb-backup" {
			report, err = verifyFlatfileMaria(c)
		} else {
			b, err := backendForMode(c, mode)
			if err != nil {
				return err
			}
			report, err = storage.VerifyBackends(b, b, nil)
		}
		if err != nil {
			return err
		}
		jsonOut, _ := cmd.Flags().GetBool("json")
		if jsonOut {
			out, _ := json.MarshalIndent(report, "", "  ")
			fmt.Fprintln(cmd.OutOrStdout(), string(out))
			return nil
		}
		fmt.Fprintf(cmd.OutOrStdout(), "compared: %d\nmissing: %d\nchanged: %d\nextra: %d\n", report.Compared, len(report.Missing), len(report.Changed), len(report.Extra))
		if !verifyOK(report) {
			return fmt.Errorf("storage verification failed")
		}
		return nil
	},
}

var storageExportFlatfileCmd = &cobra.Command{
	Use:   "export-flatfile <output-dir>",
	Short: "Export MariaDB contents to an inspectable flat-file directory",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}
		from, _ := cmd.Flags().GetString("from")
		if from == "" {
			from = "mariadb-primary"
		}
		user, _ := cmd.Flags().GetString("user")
		filter := storage.CopyFilter(nil)
		if user != "" {
			filter = func(u, rel string) bool { return u == user }
		}
		src, err := backendForMode(c, normalizeStorageMode(from))
		if err != nil {
			return err
		}
		manifest, err := storage.ExportBackendFlatfile(src, args[0], filter)
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "exported %d file(s) to %s\n", len(manifest.Files), args[0])
		return nil
	},
}

func init() {
	storageMigrateCmd.Flags().Bool("dry-run", false, "plan migration without copying or switching mode")
	storageMigrateCmd.Flags().Bool("no-backup", false, "skip pre-migration flat-file export")
	storageVerifyCmd.Flags().Bool("json", false, "output JSON")
	storageExportFlatfileCmd.Flags().String("from", "", "source mode, defaults to MariaDB when configured")
	storageExportFlatfileCmd.Flags().String("user", "", "export only one user")
	storageCmd.AddCommand(storageMigrateCmd, storageEnableMariaBackupCmd, storageDisableMariaBackupCmd, storageStatusCmd, storageVerifyCmd, storageExportFlatfileCmd)
}

func backendForMode(c *config.Config, mode string) (storage.Backend, error) {
	cc := &config.Config{
		StorageDriver: mode,
		Storage:       config.StorageConfig{Mode: mode},
		Redis:         c.Redis,
		Maria:         c.Maria,
	}
	return storage.NewBackend(cc, storageRoot)
}

func normalizeStorageMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "disk", "flatfile":
		return "flatfile"
	case "maria", "mariadb", "mysql", "mariadb-primary":
		return "mariadb-primary"
	default:
		return strings.ToLower(strings.TrimSpace(mode))
	}
}

func validMigration(from, to string) bool {
	return (from == "flatfile" && to == "mariadb-primary") || (from == "mariadb-primary" && to == "flatfile")
}

func setStorageMode(c *config.Config, mode string) {
	c.StorageDriver = mode
	c.Storage.Mode = mode
}

func verifyFlatfileMaria(c *config.Config) (storage.VerifyReport, error) {
	flat, err := backendForMode(c, "flatfile")
	if err != nil {
		return storage.VerifyReport{}, err
	}
	maria, err := backendForMode(c, "mariadb-primary")
	if err != nil {
		return storage.VerifyReport{}, err
	}
	return storage.VerifyBackends(flat, maria, nil)
}

func verifyOK(report storage.VerifyReport) bool {
	return len(report.Missing) == 0 && len(report.Changed) == 0 && len(report.Extra) == 0
}

func syncState(report storage.VerifyReport) string {
	if verifyOK(report) {
		return "verified"
	}
	return "out_of_sync"
}
