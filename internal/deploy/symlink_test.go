// SPDX-License-Identifier: AGPL-3.0-or-later

package deploy

import (
	"os"
	"path/filepath"
	"testing"
)

// plantLink makes dir/conf a symbolic link to outside, as a container that
// bind-mounts dir/conf could, and gives outside a file of its own.
func plantLink(t *testing.T) (dir, outside string) {
	t.Helper()
	dir, outside = t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "app.conf"), []byte("theirs"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "conf")); err != nil {
		t.Fatal(err)
	}
	return dir, outside
}

func outsideUntouched(t *testing.T, outside string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(outside, "app.conf")) //nolint:gosec // the test's own file
	if err != nil || string(raw) != "theirs" {
		t.Fatalf("the file outside changed: %q %v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(outside, "new.conf")); err == nil {
		t.Fatal("a file was written outside the stack directory")
	}
}

// A rendered file under a swapped-in link is refused, not written outside.
func TestWriteFilesStaysInside(t *testing.T) {
	dir, outside := plantLink(t)
	err := writeFiles(dir, map[string][]byte{"conf/app.conf": []byte("ours"), "conf/new.conf": []byte("ours")}, nil)
	if err == nil {
		t.Fatal("writing through a link out of the directory must fail")
	}
	outsideUntouched(t, outside)
}

// A file of the last version under a swapped-in link isn't deleted outside.
func TestWriteFilesRemovesInsideOnly(t *testing.T) {
	dir, outside := plantLink(t)
	if err := writeFiles(dir, map[string][]byte{"compose.yaml": []byte("x")}, &Manifest{Files: []string{"conf/app.conf"}}); err == nil {
		t.Fatal("removing through a link out of the directory must fail")
	}
	outsideUntouched(t, outside)
}

// Restoring a version that had no files (nothing was backed up, so there is
// no prev folder) removes what the failed apply wrote, as before.
func TestRestoreWithoutBackup(t *testing.T) {
	dir := t.TempDir()
	if err := writeFiles(dir, map[string][]byte{"compose.yaml": []byte("x")}, nil); err != nil {
		t.Fatal(err)
	}
	if err := restore(dir, map[string][]byte{"compose.yaml": []byte("x")}, &Manifest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "compose.yaml")); err == nil {
		t.Error("the new file is still there")
	}
}

// The backup of the last version doesn't read through a swapped-in link.
func TestBackupStaysInside(t *testing.T) {
	dir, outside := plantLink(t)
	if err := backup(dir, &Manifest{Files: []string{"conf/app.conf"}}); err == nil {
		t.Fatal("reading through a link out of the directory must fail")
	}
	if _, err := os.Stat(filepath.Join(dir, metaDir, "prev", "conf", "app.conf")); err == nil {
		t.Fatal("a file from outside was copied into the backup")
	}
	outsideUntouched(t, outside)
}
