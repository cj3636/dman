//go:build unix

package config

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func validateConfigFilePermissions(info os.FileInfo, plaintext bool) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("config ownership information is unavailable")
	}
	owner := uint64(stat.Uid)
	effective := uint64(os.Geteuid())
	if owner != effective && owner != 0 {
		return fmt.Errorf("config must be owned by effective user %d or root; got owner %d", effective, owner)
	}
	permissions := info.Mode().Perm()
	if permissions&0o022 != 0 {
		return fmt.Errorf("config must not be group- or other-writable; got permissions %#o", permissions)
	}
	if plaintext && permissions&0o077 != 0 {
		return fmt.Errorf("plaintext token requires config permissions 0600 or stricter; got %#o", permissions)
	}
	return nil
}
