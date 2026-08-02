//go:build !unix && !windows

package config

import "os"

// Platforms without portable owner information retain the regular-file and
// stable-read checks. Operators must secure the file with platform ACLs.
func validateConfigFilePermissions(os.FileInfo, bool) error { return nil }
