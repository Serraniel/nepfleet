// SPDX-License-Identifier: AGPL-3.0-or-later

package atomicfile

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manifest.json")
	if err := WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(path, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "new" {
		t.Errorf("%q", b)
	}
	if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	// No temporary files are left.
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("%v", ents)
	}
}

// On a full disk: the old file stays whole. NEPFLEET_TEST_FULL_DIR names an
// empty directory on a small filesystem of its own (a tmpfs), which this
// fills.
func TestWriteFileDiskFull(t *testing.T) {
	dir := os.Getenv("NEPFLEET_TEST_FULL_DIR")
	if dir == "" {
		t.Skip("set NEPFLEET_TEST_FULL_DIR to a directory on a small tmpfs")
	}
	path, plain := filepath.Join(dir, "manifest.json"), filepath.Join(dir, "plain.json")
	if err := WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Fill what's left.
	f, err := os.Create(filepath.Join(dir, "filler"))
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 4096)
	for {
		if _, err := f.Write(chunk); err != nil {
			break
		}
	}
	_ = f.Close()
	if err := WriteFile(path, make([]byte, 64<<10), 0o600); err == nil {
		t.Fatal("wrote 64 KiB to a full disk")
	}
	if b, _ := os.ReadFile(path); string(b) != "old" {
		t.Errorf("after a full disk: %d bytes %q", len(b), b)
	}
	// What os.WriteFile does instead: it empties the file first.
	_ = os.WriteFile(plain, make([]byte, 64<<10), 0o600)
	b, _ := os.ReadFile(plain)
	t.Logf("os.WriteFile on the full disk left %d bytes, not %q", len(b), "old")
}

// A write that can't finish leaves the old file whole.
func TestWriteFileFailureKeepsOld(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	if err := WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The target is a directory now: the rename fails, after the write.
	sub := filepath.Join(dir, "d")
	if err := os.MkdirAll(filepath.Join(sub, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(sub, []byte("new"), 0o600); err == nil {
		t.Fatal("wrote over a directory")
	}
	if b, _ := os.ReadFile(path); string(b) != "old" {
		t.Errorf("%q", b)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 2 {
		t.Errorf("left behind: %v", ents)
	}
}
