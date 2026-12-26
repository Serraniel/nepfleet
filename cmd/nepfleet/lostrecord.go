// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Serraniel/nepfleet/internal/deploy"
	"github.com/Serraniel/nepfleet/internal/fleet"
	"github.com/Serraniel/nepfleet/internal/lock"
	"github.com/Serraniel/nepfleet/internal/template"
)

// lockHistory is how many revisions of lock.yaml are compared with what runs.
const lockHistory = 50

// planLostRecord looks at a stack without a record of an apply here. Usually it
// is new. If it runs, the record was lost, and with it the template version
// its data is at: treated as new, it would skip a migration. Git and Docker
// still know the version (runningVersion).
func (e *env) planLostRecord(pr *prepared) {
	p := pr.plan
	if len(pr.tpl.Spec.Migrations) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	running, err := deploy.RunningImages(ctx, deploy.Docker{}, p.Stack, p.Mode)
	if err != nil || len(running) == 0 {
		return // no Docker to ask (an apply fails then), or nothing runs: a new stack
	}
	version := e.runningVersion(pr.stack, running)
	if version == "" {
		p.Destructive = append(p.Destructive, fmt.Sprintf("this stack runs, but NepFleet's record of it is lost and nothing says which template version it is at, so no migration runs: continue only if it needs none on the way to %s", pr.tpl.Spec.Version))
		return
	}
	path, err := template.UpgradePath(pr.tpl.Spec.Migrations, version, pr.tpl.Spec.Version)
	switch {
	case errors.Is(err, template.ErrDowngrade):
		p.Destructive = append(p.Destructive, downgradeWarning(version, pr.tpl.Spec.Version))
	case err != nil:
		p.MigrationError = err.Error()
	case len(path) > 0:
		// Migrating needs the files of the version that runs, which are gone
		// too. Adopting that version brings them back.
		p.MigrationError = fmt.Sprintf("it still runs template version %s, and NepFleet's record of it is lost: set spec.template.version to %s, run nepfleet adopt %s, then set it to %s again to migrate",
			version, version, p.Stack, pr.tpl.Spec.Version)
	}
}

// runningVersion is the template version whose apply started the containers
// that run now. An apply pins its image digests and template commit in
// lock.yaml, so the revision with the running digests names it. "" when none
// has them (neptide updated an image, for example), or several versions do.
func (e *env) runningVersion(s *fleet.Stack, running [][]string) string {
	ref := *s.Spec.Template
	ref.Version = "" // whichever the commit has
	found := ""
	for _, l := range e.lockRevisions(s) {
		if l.Template == nil || l.Template.Source != ref.Source || !runs(l, running) {
			continue
		}
		tpl, _, err := e.resolver.TemplateAt(ref, l.Template.Commit)
		if err != nil || (found != "" && found != tpl.Spec.Version) {
			return ""
		}
		found = tpl.Spec.Version
	}
	return found
}

// lockRevisions are the stack's lock.yaml now and in the commits that changed
// it, newest first.
func (e *env) lockRevisions(s *fleet.Stack) []*lock.Lock {
	var out []*lock.Lock
	if l, err := lock.Load(s.Dir); err == nil {
		out = append(out, l)
	}
	rel := filepath.ToSlash(filepath.Join(relTo(e.fleet.Dir, s.Dir), lock.File))
	log, err := gitOut(e.fleet.Dir, "log", fmt.Sprintf("-n%d", lockHistory), "--format=%H", "--", rel)
	if err != nil {
		return out
	}
	for _, commit := range strings.Fields(log) {
		raw, err := gitOut(e.fleet.Dir, "show", commit+":"+rel)
		if err != nil {
			continue // the commit removed it
		}
		if l, err := lock.Parse([]byte(raw), s.Dir); err == nil {
			out = append(out, l)
		}
	}
	return out
}

// runs says whether l pins every running image. One without a registry digest
// (built locally) says nothing, unless there is no other.
func runs(l *lock.Lock, running [][]string) bool {
	pinned := map[string]bool{}
	for _, d := range l.Images {
		pinned[d] = true
	}
	registry := false
	for _, digests := range running {
		if len(digests) == 0 {
			continue
		}
		registry = true
		ok := false
		for _, d := range digests {
			ok = ok || pinned[d]
		}
		if !ok {
			return false
		}
	}
	return registry
}

func downgradeWarning(from, to string) string {
	return fmt.Sprintf("goes back from template version %s to %s; the data isn't migrated back, so restore a backup if the newer version changed it, as upgrading again runs its migrations again", from, to)
}
