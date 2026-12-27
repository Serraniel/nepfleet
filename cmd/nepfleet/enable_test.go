// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"strings"
	"testing"

	"github.com/Serraniel/nepfleet/internal/fleet"
)

func TestFeatures(t *testing.T) {
	seen := map[string]bool{}
	for _, f := range features {
		if seen[f.Name] || seen["tpl:"+f.Template] || !fleet.ValidName(f.Template) || f.What == "" {
			t.Errorf("feature %+v: duplicate or invalid", f)
		}
		seen[f.Name], seen["tpl:"+f.Template] = true, true
	}
}

// enable --help shows how to use it, outside a fleet too, instead of only
// "flag: help requested".
func TestEnableHelp(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, arg := range []string{"-h", "-help", "--help"} {
		var out, errOut strings.Builder
		if err := cmdEnable([]string{arg}, &out, &errOut); err != nil {
			t.Fatalf("%s: %v", arg, err)
		}
		for _, want := range []string{"usage: nepfleet enable", "--target", "backups"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: no %q in:\n%s", arg, want, out.String())
			}
		}
	}
}

func TestPositional(t *testing.T) {
	if p := positional([]string{"--target", "nas", "--set", "DOMAIN=x", "second"}); len(p) != 1 || p[0] != "second" {
		t.Errorf("positional = %v", p)
	}
	if p := positional([]string{"--set", "DOMAIN=x"}); len(p) != 0 {
		t.Errorf("positional = %v", p)
	}
}
