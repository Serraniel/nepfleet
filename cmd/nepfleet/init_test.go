// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

// A flag after init is never taken as the directory to create.
func TestInitFlagsAreNotDirectories(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, arg := range []string{"--help", "-h", "-help"} {
		var out strings.Builder
		if err := run([]string{"init", arg}, &out, io.Discard); err != nil {
			t.Errorf("init %s: %v", arg, err)
		}
		if !strings.Contains(out.String(), "usage: nepfleet init") {
			t.Errorf("init %s printed %q", arg, out.String())
		}
	}
	if err := run([]string{"init", "--bare"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "no flags") {
		t.Errorf("init --bare: %v", err)
	}
	if err := run([]string{"init", "a", "b"}, io.Discard, io.Discard); err == nil {
		t.Error("init with two directories must be refused")
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("init made %v", entries)
	}
}
