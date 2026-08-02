//go:build windows

package config

import "os"

// Windows file security is ACL-based rather than represented by Go permission
// bits. The config must still be a non-symlink regular file; operators should
// restrict its ACL when using a plaintext token.
func validateConfigFilePermissions(os.FileInfo, bool) error { return nil }
