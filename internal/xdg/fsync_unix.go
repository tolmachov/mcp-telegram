//go:build !windows

package xdg

import (
	"fmt"
	"os"
)

// fsyncDir flushes a directory's own metadata (the entries created/renamed
// within it) to stable storage.
func fsyncDir(dir string) error {
	d, err := os.Open(dir) //nolint:gosec // G304: dir is the internal state directory (XDG-derived), not request input.
	if err != nil {
		return fmt.Errorf("opening directory: %w", err)
	}
	if err := d.Sync(); err != nil {
		_ = d.Close()
		return fmt.Errorf("fsyncing directory: %w", err)
	}
	if err := d.Close(); err != nil {
		return fmt.Errorf("closing directory: %w", err)
	}
	return nil
}
