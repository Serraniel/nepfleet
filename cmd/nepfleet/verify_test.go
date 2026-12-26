// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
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
