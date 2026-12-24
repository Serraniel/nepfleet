// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Serraniel/nepfleet/internal/deploy"
	"github.com/Serraniel/nepfleet/internal/fleet"
	"github.com/Serraniel/nepfleet/internal/lock"
	"github.com/Serraniel/nepfleet/internal/template"
)

// A revision of a stack that ran stably gets a git tag, so there is a version
// to go back to that is known to work:
//
//	good/<stack>/<date it was marked>-<short commit>
//
// Nothing else is written down (docs/decisions.md, D15): how long it has run
// comes from the commit and from when its containers were made.

// knownGoodAfter is how long a revision has to run without a difference.
const knownGoodAfter = 24 * time.Hour

const goodTags = "good/"

// uncleanRun is a stack's differences in the rounds up to now.
type uncleanRun struct {
	rounds int
	last   time.Time // the last round that counted against it
}

// markGood tags the revision of each stack that has run for goodAfter without
// a difference. Only stacks whose revision has no tag yet are looked at.
func (r *reconciler) markGood(ctx context.Context, now time.Time) {
	if r.goodAfter <= 0 {
		return
	}
	e, err := r.c.open() // an apply in this round moved the repository
	if err != nil {
		return // once has logged it
	}
	stacks, err := e.stacks(nil)
	if err != nil {
		return
	}
	for _, s := range stacks {
		if ctx.Err() != nil {
			return
		}
		name := s.Metadata.Name
		commit, since, err := stackRevision(e.fleet.Dir, relTo(e.fleet.Dir, s.Dir))
		if err != nil || commit == "" || isGood(e.fleet.Dir, name, commit) {
			delete(r.unclean, name)
			continue
		}
		rep, err := e.verify(ctx, deploy.Docker{}, []string{name}, deploy.VerifyOptions{MaxRestarts: 5})
		if err != nil {
			fmt.Fprintf(r.log, "known good: %s: %v\n", name, err)
			continue
		}
		u := r.unclean[name]
		if !rep.Stacks[0].Clean {
			// Once can be a backup that stops the containers for a moment.
			if u.rounds++; u.rounds > 1 {
				u.last = now
			}
			r.unclean[name] = u
			continue
		}
		u.rounds = 0
		r.unclean[name] = u
		changed, err := deploy.ChangedAt(ctx, deploy.Docker{}, name, s.Spec.Mode)
		if err != nil || changed.IsZero() {
			continue
		}
		for _, t := range []time.Time{changed, u.last} {
			if t.After(since) {
				since = t
			}
		}
		if now.Sub(since) < r.goodAfter {
			continue
		}
		tag := fmt.Sprintf("%s%s/%s-%s", goodTags, name, now.UTC().Format(time.DateOnly), commit[:12])
		// Not git tag: tag.gpgSign would ask for a key.
		if _, err := gitOut(e.fleet.Dir, "update-ref", "refs/tags/"+tag, commit); err != nil {
			fmt.Fprintf(r.log, "known good: %s: %v\n", name, err)
			continue
		}
		delete(r.unclean, name)
		fmt.Fprintf(r.log, "known good: %s has run %s for %s without a difference (%s)\n", name, commit[:7], r.goodAfter, tag)
	}
}

// stackRevision is the last commit that changed a stack's directory, and when
// it was made. Empty while the directory has uncommitted changes.
func stackRevision(dir, rel string) (string, time.Time, error) {
	if out, err := gitOut(dir, "status", "--porcelain", "--", rel); err != nil || strings.TrimSpace(out) != "" {
		return "", time.Time{}, err
	}
	out, err := gitOut(dir, "log", "-n1", "--format=%H %ct", "--", rel)
	if err != nil {
		return "", time.Time{}, err
	}
	commit, at, ok := strings.Cut(strings.TrimSpace(out), " ")
	if !ok {
		return "", time.Time{}, nil
	}
	sec, err := strconv.ParseInt(at, 10, 64)
	return commit, time.Unix(sec, 0), err
}

// goodCommits are the revisions of a stack that ran stably, newest first, as
// far as the current history has them.
func goodCommits(dir, stack string) []string {
	out, err := gitOut(dir, "for-each-ref", "--merged=HEAD", "--sort=-committerdate", "--format=%(objectname)", "refs/tags/"+goodTags+stack+"/")
	if err != nil {
		return nil
	}
	return strings.Fields(out)
}

func isGood(dir, stack, commit string) bool {
	for _, c := range goodCommits(dir, stack) {
		if c == commit {
			return true
		}
	}
	return false
}

// rollbackLastGood goes back to the newest known-good version of a stack.
func (e *env) rollbackLastGood(c common, name string, o rollbackOptions, stdout, stderr io.Writer) error {
	s, err := e.fleet.LoadStack(name)
	if err != nil {
		return err
	}
	good := goodCommits(e.fleet.Dir, name)
	if len(good) == 0 {
		return fmt.Errorf("no version of %s is known to be good yet: nepfleet serve marks one once it has run stably (see nepfleet history %s for all versions)", name, name)
	}
	rel := relTo(e.fleet.Dir, s.Dir)
	if out, err := gitOut(e.fleet.Dir, "diff", "--name-only", good[0], "--", rel); err != nil {
		return err
	} else if strings.TrimSpace(out) == "" {
		fmt.Fprintf(stdout, "%s: already at its last known-good version %s; if it doesn't run as it should, nepfleet apply %s repairs it\n", name, good[0][:7], name)
		return nil
	}
	if !o.confirm {
		if err := e.migratedSince(s, good[0]); err != nil {
			return err
		}
	}
	return e.rollback(c, name, good[0], o, stdout, stderr)
}

// migratedSince refuses to go back to a commit from before a data migration:
// the old version can't read the migrated data.
func (e *env) migratedSince(s *fleet.Stack, commit string) error {
	if s.Spec.Template == nil {
		return nil
	}
	now, err := e.pinnedTemplate(s)
	if err != nil {
		return err
	}
	raw, err := gitOut(e.fleet.Dir, "show", commit+":"+filepath.ToSlash(filepath.Join(relTo(e.fleet.Dir, s.Dir), lock.File)))
	if err != nil {
		return nil // nothing was pinned then: the apply compares the versions itself
	}
	l, err := lock.Parse([]byte(raw), s.Dir)
	if err != nil || l.Template == nil || l.Template.Source != s.Spec.Template.Source {
		return nil //nolint:nilerr // as above
	}
	ref := *s.Spec.Template
	ref.Version = ""
	then, _, err := e.resolver.TemplateAt(ref, l.Template.Commit)
	if err != nil {
		return nil //nolint:nilerr // as above
	}
	path, err := template.UpgradePath(now.Spec.Migrations, then.Spec.Version, now.Spec.Version)
	if err != nil || len(path) == 0 {
		return nil //nolint:nilerr // no migration in between
	}
	name := s.Metadata.Name
	return fmt.Errorf("the data was migrated since that version (template %s → %s), and the older version can't be expected to read it: go back with --confirm, then put back the backup from before the migration with nepfleet restore %s", then.Spec.Version, now.Spec.Version, name)
}
