// SPDX-License-Identifier: AGPL-3.0-or-later

// Package atomicfile writes a file so that a reader sees the old content or
// the new, never part of either: a full disk or a kill in between leaves the
// old file as it was.
package atomicfile

import (
	"os"
	"path/filepath"
)

// WriteFile is os.WriteFile through a temporary file in the same directory,
// flushed to disk, then renamed over path.
func WriteFile(path string, data []byte, perm os.FileMode) (err error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err = tmp.Chmod(perm); err != nil {
		return err
	}
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	// The rename itself, through a crash of the machine.
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
