// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/Serraniel/nepfleet/internal/deploy"
)

// Lost state (no record, no files) is no drift; a missing file next to a
// record, or a changed one, is.
func TestFileFindingsLostState(t *testing.T) {
	added := []deploy.Change{{Path: "compose.yaml", Kind: deploy.Added}, {Path: ".env", Kind: deploy.Added}, {Path: "image web", Kind: deploy.Changed}}
	if got := fileFindings(&deploy.Plan{First: true, Changes: added}); len(got) != 0 {
		t.Errorf("state gone: %+v", got)
	}
	if got := fileFindings(&deploy.Plan{Changes: added}); len(got) != 2 {
		t.Errorf("with a record: %+v", got)
	}
	mixed := append(added, deploy.Change{Path: "config.yml", Kind: deploy.Changed})
	if got := fileFindings(&deploy.Plan{First: true, Changes: mixed}); len(got) != 3 {
		t.Errorf("a changed file without a record: %+v", got)
	}
}

// A stack or an integration that couldn't be asked isn't drift: the summary
// and the error say what was and wasn't checked.
func TestVerifySummary(t *testing.T) {
	ok := stackReport{Stack: "a", Clean: true}
	drift := stackReport{Stack: "b", Findings: []deploy.Finding{{Kind: deploy.FindingImage, Detail: "x"}}}
	unasked := stackReport{Stack: "c", Error: "git fetch: timeout"}
	for name, tc := range map[string]struct {
		rep  verifyReport
		line string
		err  error
	}{
		"clean": {verifyReport{Clean: true, Stacks: []stackReport{ok, ok}}, "2 stacks run as commit 0123456789ab says", nil},
		"drift": {verifyReport{Stacks: []stackReport{ok, drift}}, "1 of 2 stacks differ from commit 0123456789ab", errDrift},
		"drift and unchecked": {verifyReport{Stacks: []stackReport{drift, unasked, ok}, Errors: []string{"caddy can't be asked"}},
			"1 of 3 stacks differ from commit 0123456789ab; 1 couldn't be compared; 1 check couldn't run", errDrift},
		"a check couldn't run": {verifyReport{Stacks: []stackReport{ok, ok}, Errors: []string{"caddy can't be asked"}},
			"2 stacks run as commit 0123456789ab says; 1 check couldn't run", errUnchecked},
		"a stack couldn't be compared": {verifyReport{Stacks: []stackReport{ok, unasked}},
			"1 of 2 stacks run as commit 0123456789ab says; 1 couldn't be compared", errUnchecked},
		"a stray": {verifyReport{Stacks: []stackReport{ok}, Strays: []string{"old"}}, "1 stacks run as commit 0123456789ab says; 1 not in it", errDrift},
	} {
		tc.rep.Commit = "0123456789abcdef"
		var b strings.Builder
		printVerify(&b, &tc.rep)
		lines := strings.Split(strings.TrimSpace(b.String()), "\n")
		if got := lines[len(lines)-1]; got != tc.line {
			t.Errorf("%s: summary %q, want %q", name, got, tc.line)
		}
		if err := tc.rep.outcome(); !errors.Is(err, tc.err) {
			t.Errorf("%s: error %v, want %v", name, err, tc.err)
		}
	}
}
