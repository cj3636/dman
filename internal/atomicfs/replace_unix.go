//go:build !windows

package atomicfs

import "os"

func replaceFile(source, target string) error {
	return os.Rename(source, target)
}
