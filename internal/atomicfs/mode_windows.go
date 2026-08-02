//go:build windows

package atomicfs

// Windows exposes only the read-only attribute through os.Chmod. Go reports a
// writable regular file as 0666 and a read-only file as 0444.
func normalizeMode(mode uint32) uint32 {
	if mode&0o200 == 0 {
		return 0o444
	}
	return 0o666
}
