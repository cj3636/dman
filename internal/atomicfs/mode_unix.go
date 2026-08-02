//go:build !windows

package atomicfs

func normalizeMode(mode uint32) uint32 { return mode & 0o777 }
