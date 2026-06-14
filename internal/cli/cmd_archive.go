package cli

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"git.tyss.io/cj3636/dman/internal/buildinfo"
	"git.tyss.io/cj3636/dman/internal/plan"
	"git.tyss.io/cj3636/dman/internal/scan"
	"git.tyss.io/cj3636/dman/pkg/model"
	"github.com/spf13/cobra"
)

var archiveCmd = &cobra.Command{
	Use:   "archive",
	Short: "Local archive management",
}

type ArchiveManifest struct {
	FormatVersion int                `json:"format_version"`
	Version       string             `json:"version"`
	Timestamp     time.Time          `json:"timestamp"`
	Files         []model.BackupFile `json:"files"`
}

var archiveExportCmd = &cobra.Command{
	Use:   "export <output.tar>",
	Short: "Export monitored files to a local archive",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}

		outPath := args[0]
		scanner := scan.New()
		inv, err := scanner.InventoryFor(c.UsersList())
		if err != nil {
			return err
		}

		f, err := os.Create(outPath)
		if err != nil {
			return err
		}
		defer f.Close()

		tw := tar.NewWriter(f)
		defer tw.Close()

		manifest := ArchiveManifest{
			FormatVersion: 1,
			Version:       buildinfo.Version,
			Timestamp:     time.Now(),
		}

		for _, item := range inv {
			u := c.Users[item.User]
			abs := filepath.Join(u.Home, item.Path)

			file, err := os.Open(abs)
			if err != nil {
				continue
			}

			hdr := &tar.Header{
				Name:     filepath.ToSlash(filepath.Join(item.User, item.Path)),
				Mode:     0o644,
				Size:     item.Size,
				ModTime:  time.Unix(item.MTime, 0),
				Typeflag: tar.TypeReg,
			}

			if err := tw.WriteHeader(hdr); err != nil {
				file.Close()
				continue
			}

			if _, err := io.Copy(tw, file); err != nil {
				file.Close()
				continue
			}
			file.Close()

			manifest.Files = append(manifest.Files, model.BackupFile{
				User: item.User,
				Path: item.Path,
				Size: item.Size,
				Hash: item.Hash,
			})
		}

		mb, _ := json.Marshal(manifest)
		mhdr := &tar.Header{
			Name:     "_manifest.json",
			Mode:     0o644,
			Size:     int64(len(mb)),
			ModTime:  time.Now(),
			Typeflag: tar.TypeReg,
		}
		tw.WriteHeader(mhdr)
		tw.Write(mb)

		fmt.Printf("Exported %d files to %s\n", len(manifest.Files), outPath)
		return nil
	},
}

var archiveInspectCmd = &cobra.Command{
	Use:   "inspect <archive.tar>",
	Short: "Inspect a local archive",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		f, err := os.Open(args[0])
		if err != nil {
			return err
		}
		defer f.Close()

		tr := tar.NewReader(f)
		var manifest *ArchiveManifest
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				continue
			}
			if hdr.Name == "_manifest.json" {
				var m ArchiveManifest
				if err := json.NewDecoder(tr).Decode(&m); err == nil {
					manifest = &m
				}
				break
			}
		}

		if manifest == nil {
			return fmt.Errorf("no manifest found in archive")
		}

		fmt.Printf("Archive Format: %d\n", manifest.FormatVersion)
		fmt.Printf("dman Version: %s\n", manifest.Version)
		fmt.Printf("Created: %s\n", manifest.Timestamp)
		fmt.Printf("Files: %d\n", len(manifest.Files))
		fmt.Println("Manifest:")
		for _, file := range manifest.Files {
			fmt.Printf("  [%s] %s (%d bytes, %s)\n", file.User, file.Path, file.Size, file.Hash)
		}
		return nil
	},
}

var archiveVerifyCmd = &cobra.Command{
	Use:   "verify <archive.tar>",
	Short: "Verify a local archive's integrity",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		f, err := os.Open(args[0])
		if err != nil {
			return err
		}
		defer f.Close()

		tr := tar.NewReader(f)
		var manifest *ArchiveManifest

		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				continue
			}
			if hdr.Name == "_manifest.json" {
				var m ArchiveManifest
				if err := json.NewDecoder(tr).Decode(&m); err == nil {
					manifest = &m
				}
				break
			}
		}

		if manifest == nil {
			return fmt.Errorf("no manifest found in archive")
		}

		f.Seek(0, 0)
		tr = tar.NewReader(f)

		verified := 0
		hashMap := make(map[string]string)
		for _, mf := range manifest.Files {
			hashMap[filepath.ToSlash(filepath.Join(mf.User, mf.Path))] = mf.Hash
		}

		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				continue
			}
			if hdr.Name == "_manifest.json" {
				continue
			}

			expected, ok := hashMap[hdr.Name]
			if !ok {
				fmt.Printf("Warning: file %s in archive not in manifest\n", hdr.Name)
				continue
			}

			h := sha256.New()
			io.Copy(h, tr)
			actual := hex.EncodeToString(h.Sum(nil))
			if expected != actual {
				return fmt.Errorf("hash mismatch for %s: expected %s, got %s", hdr.Name, expected, actual)
			}

			verified++
		}

		fmt.Printf("Verified %d/%d files successfully.\n", verified, len(manifest.Files))
		return nil
	},
}

var archiveImportDryRun bool
var archiveImportVerbose bool
var archiveImportJSON bool

var archiveImportCmd = &cobra.Command{
	Use:   "import <archive.tar>",
	Short: "Import a local archive (installs files locally)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}

		f, err := os.Open(args[0])
		if err != nil {
			return err
		}
		defer f.Close()

		tr := tar.NewReader(f)
		var manifest *ArchiveManifest

		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				continue
			}
			if hdr.Name == "_manifest.json" {
				var m ArchiveManifest
				if err := json.NewDecoder(tr).Decode(&m); err == nil {
					manifest = &m
				}
				break
			}
		}

		if manifest == nil {
			return fmt.Errorf("no manifest found in archive")
		}

		var changes []model.Change
		for _, mf := range manifest.Files {
			changes = append(changes, model.Change{
				User:       mf.User,
				Path:       mf.Path,
				Type:       model.ChangeModify,
				Size:       mf.Size,
				Hash:       mf.Hash,
				ServerSize: mf.Size,
				ServerHash: mf.Hash,
			})
		}

		p := plan.BuildPlan("import", changes)
		if archiveImportDryRun {
			plan.PrintPlan(p, archiveImportJSON, archiveImportVerbose)
			return nil
		}

		f.Seek(0, 0)
		tr = tar.NewReader(f)

		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				continue
			}
			if hdr.Name == "_manifest.json" {
				continue
			}

			u, rel := parseUserRelArchive(hdr.Name)
			usr, ok := c.Users[u]
			if !ok {
				continue
			}

			abs := filepath.Join(usr.Home, rel)
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				return err
			}

			h := sha256.New()
			tmp, err := os.CreateTemp(filepath.Dir(abs), "import-*")
			if err != nil {
				continue
			}
			mw := io.MultiWriter(tmp, h)
			io.Copy(mw, tr)

			actual := hex.EncodeToString(h.Sum(nil))

			var expected string
			for _, mf := range manifest.Files {
				if mf.User == u && mf.Path == rel {
					expected = mf.Hash
					break
				}
			}

			if expected != "" && expected != actual {
				tmp.Close()
				os.Remove(tmp.Name())
				return fmt.Errorf("hash mismatch for %s", hdr.Name)
			}
			tmp.Close()
			os.Rename(tmp.Name(), abs)

			if !archiveImportJSON {
				fmt.Printf("imported %s\n", hdr.Name)
			}
		}

		if archiveImportJSON {
			fmt.Printf("{\"files\":%d}\n", len(manifest.Files))
		}
		return nil
	},
}

func parseUserRelArchive(path string) (string, string) {
	path = filepath.ToSlash(path)
	for i, c := range path {
		if c == '/' {
			return path[:i], path[i+1:]
		}
	}
	return "", path
}

func init() {
	archiveImportCmd.Flags().BoolVar(&archiveImportDryRun, "dry-run", false, "plan operation without executing")
	archiveImportCmd.Flags().BoolVar(&archiveImportVerbose, "verbose", false, "show detailed plan actions")
	archiveImportCmd.Flags().BoolVar(&archiveImportJSON, "json", false, "output JSON summary")

	archiveCmd.AddCommand(archiveExportCmd, archiveInspectCmd, archiveVerifyCmd, archiveImportCmd)
	// Add root command in root init typically, but here we can just do:
}
