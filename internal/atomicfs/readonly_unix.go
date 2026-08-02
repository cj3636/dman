//go:build !windows

package atomicfs

import (
	"os"

	"git.tyss.io/cj3636/dman/internal/plan"
)

func prepareTargetMutation(_ string, _ *plan.FileState) (func() error, error) {
	return nil, nil
}

func removeFile(path string) error { return os.Remove(path) }
