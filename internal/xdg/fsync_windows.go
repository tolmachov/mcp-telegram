//go:build windows

package xdg

// fsyncDir is a no-op on Windows: FlushFileBuffers requires GENERIC_WRITE and
// fails with ERROR_ACCESS_DENIED on a read-only directory handle. NTFS
// metadata updates for MoveFileEx/os.Rename do not use POSIX directory fsync.
func fsyncDir(string) error { return nil }
