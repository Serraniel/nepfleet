// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Serraniel/nepfleet/internal/api"
	"github.com/Serraniel/nepfleet/internal/deploy"
	"github.com/Serraniel/nepfleet/internal/notify"
)

// updateAction is what to do about a stack's images on this run.
type updateAction int

const (
	updateNothing updateAction = iota
	updateNotify
	updateApply
	updateWait // something to apply, but not now
)

// decideUpdate looks at a stack's setting and what the registry has. A rebuilt tag
// can apply by itself: the compose file and lock say which tag, and only its digest
// moves. A newer tag comes with a template update, which a person reviews.
func decideUpdate(mode string, updates []imageUpdate, inWindow, dirty bool) updateAction {
	rebuilt := slices.ContainsFunc(updates, func(u imageUpdate) bool { return u.Rebuilt })
	newer := slices.ContainsFunc(updates, func(u imageUpdate) bool { return u.Next != "" })
	switch {
	case mode == "off" || (!rebuilt && !newer):
		return updateNothing
	case mode != "auto" || !rebuilt:
		return updateNotify
	case dirty || !inWindow:
		return updateWait
	}
	return updateApply
}

// updateSummary says what's new, and is how a repeat is recognised.
func updateSummary(updates []imageUpdate) string {
	var parts []string
	for _, u := range updates {
		if u.Rebuilt {
			parts = append(parts, fmt.Sprintf("%s:%s was rebuilt", u.Image, u.Current))
		}
		if u.Next != "" {
			parts = append(parts, fmt.Sprintf("%s %s → %s", u.Image, u.Current, u.Next))
		}
	}
	slices.Sort(parts)
	return strings.Join(parts, ", ")
}

// rebuiltBuilds names the rebuilt images' new digests, sorted: the builds an
// automatic update would take.
func rebuiltBuilds(updates []imageUpdate) string {
	var b []string
	for _, u := range updates {
		if u.Rebuilt {
			b = append(b, u.Image+":"+u.Current+"@"+u.Digest)
		}
	}
	slices.Sort(b)
	return strings.Join(b, " ")
}

// rejectedBefore says whether an automatic update to exactly these builds
// failed here before. Kept with what notifiedOnce remembers; if it's lost,
// the build is tried once more.
func rejectedBefore(stateDir, stack, builds string) bool {
	seen, err := readNotified(filepath.Join(stateDir, "updates", "notified.json"))
	return err == nil && builds != "" && seen[stack+" (rejected)"] == builds
}

// notifiedOnce remembers what was last said per stack, so a timer doesn't repeat it.
//
// A file that can't be read counts as said: better one message missed than
// one repeated every round. It is written whole (a temporary file renamed
// over it), so a reader never sees half of it.
func notifiedOnce(stateDir, stack, summary string) (bool, error) {
	path := filepath.Join(stateDir, "updates", "notified.json")
	seen, err := readNotified(path)
	if err != nil {
		return false, err
	}
	if seen[stack] == summary {
		return false, nil
	}
	seen[stack] = summary
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return true, err
	}
	raw, err := json.Marshal(seen)
	if err != nil {
		return true, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".notified-*.json")
	if err != nil {
		return true, err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // gone after the rename
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return true, err
	}
	if err := tmp.Close(); err != nil {
		return true, err
	}
	return true, os.Rename(tmp.Name(), path)
}

// readNotified reads what notifiedOnce recorded. A file that doesn't decode
// is read once more (a writer of an older NepFleet, which wrote in place,
// may have been halfway), then started afresh.
func readNotified(path string) (map[string]string, error) {
	for try := 0; ; try++ {
		seen := map[string]string{}
		raw, err := os.ReadFile(path) //nolint:gosec // the installation's own state directory
		switch {
		case errors.Is(err, os.ErrNotExist):
			return seen, nil
		case err != nil:
			return nil, err
		case json.Unmarshal(raw, &seen) == nil:
			return seen, nil
		case try > 0:
			return map[string]string{}, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// inUpdateWindow says whether updates: auto may act now.
func (e *env) inUpdateWindow(now time.Time) (bool, error) {
	w := e.fleet.Spec.Updates.Window
	if w == nil {
		return true, nil
	}
	p, err := notify.ParsePolicy("", w.From, w.To, w.Timezone)
	if err != nil {
		return false, err
	}
	return p.InWindow(now), nil
}

// cmdUpdatesApply is what a timer runs: stacks with updates: auto take rebuilt
// images, and others hear about what's new.
func cmdUpdatesApply(args []string, stdout, stderr io.Writer) error {
	var c common
	fs := flag.NewFlagSet("updates apply", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c.register(fs)
	now := fs.Bool("now", false, "ignore spec.updates.window")
	wait := fs.Duration("wait", applyWait, "how long a new version gets to become healthy")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return runUpdates(ctx, c, fs.Args(), *now, *wait, stdout, stderr)
}

// runUpdates is updates apply: stacks with updates: auto take rebuilt images
// (in the window, unless now), and the others' news is sent once.
func runUpdates(ctx context.Context, c common, names []string, now bool, wait time.Duration, stdout, stderr io.Writer) error {
	e, err := c.open()
	if err != nil {
		return err
	}
	stacks, err := e.stacks(names)
	if err != nil {
		return err
	}
	e.resolverOnce()
	n, err := e.notifier()
	if err != nil {
		return err
	}
	inWindow, err := e.inUpdateWindow(time.Now())
	if err != nil {
		return err
	}
	// One step per stack that takes updates: the API reads the last step
	// line of a job's log as its progress (api.ProgressFrom).
	steps := 0
	for _, s := range stacks {
		if s.Spec.Updates != "off" {
			steps++
		}
	}
	step := 0
	var errs []error
	for _, s := range stacks {
		name := s.Metadata.Name
		if s.Spec.Updates == "off" {
			continue
		}
		step++
		fmt.Fprintf(stdout, "updates: step %d/%d: %s\n", step, steps, "checking "+name)
		updates, err := e.stackUpdates(ctx, s)
		if nn := ownTooNew(s, err); nn != nil {
			// Not this stack's error: said once per template version.
			e.tooOldOnce(s.Spec.Template.Source, nn, stdout)
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		rel := relTo(e.fleet.Dir, s.Dir)
		status, _ := gitOut(e.fleet.Dir, "status", "--porcelain", "--", rel)
		summary := updateSummary(updates)
		switch decideUpdate(s.Spec.Updates, updates, inWindow || now, strings.TrimSpace(status) != "") {
		case updateNothing:
			continue
		case updateNotify:
			first, err := notifiedOnce(e.stateDir, name, summary)
			if err != nil {
				fmt.Fprintf(stderr, "%s: ⚠ %v\n", name, err)
			}
			if first {
				fmt.Fprintf(stdout, "%s: %s\n", name, summary)
				e.emit(n, stdout, notify.Event{Name: "update.available", Severity: notify.Info, Stack: name, Title: name + " has updates", Message: summary})
			}
		case updateWait:
			why := "outside the update window"
			if strings.TrimSpace(status) != "" {
				why = "its folder has uncommitted changes"
			}
			fmt.Fprintf(stdout, "%s: %s, waiting: %s\n", name, summary, why)
			// Once per summary, as available: the app shows why an update
			// that would apply by itself hasn't yet.
			first, err := notifiedOnce(e.stateDir, name+" (waiting)", summary)
			if err != nil {
				fmt.Fprintf(stderr, "%s: ⚠ %v\n", name, err)
			}
			if first {
				e.emit(n, stdout, notify.Event{Name: "update.waiting", Severity: notify.Info, Stack: name,
					Title: name + " has updates waiting", Message: summary + "; waiting: " + why})
			}
		case updateApply:
			// A build that already failed its health gate here isn't tried
			// again on every round, each time stopping the stack: only once
			// the registry has a newer one.
			builds := rebuiltBuilds(updates)
			if rejectedBefore(e.stateDir, name, builds) {
				const why = "this build wasn't healthy here and was rolled back; a newer build is tried by itself"
				fmt.Fprintf(stdout, "%s: %s, waiting: %s\n", name, summary, why)
				first, err := notifiedOnce(e.stateDir, name+" (waiting)", summary+" "+builds)
				if err != nil {
					fmt.Fprintf(stderr, "%s: ⚠ %v\n", name, err)
				}
				if first {
					e.emit(n, stdout, notify.Event{Name: "update.waiting", Severity: notify.Warning, Stack: name,
						Title: name + " has updates waiting", Message: summary + "; waiting: " + why})
				}
				continue
			}
			fmt.Fprintf(stdout, "%s: %s; updating\n", name, summary)
			// Never by itself: anything that needs someone to say yes waits for them.
			check := func(p *deploy.Plan) error {
				if len(p.Destructive) > 0 {
					return fmt.Errorf("has changes that need a person: %s", strings.Join(p.Destructive, ", "))
				}
				return nil
			}
			// A rebuilt image moves only its digest. After a rollback, the
			// template stays at the commit the rollback chose.
			o := applyOptions{yes: true, wait: wait, updateLock: true, keepPin: rolledBack(e, s), check: check, noProgress: true}
			if err := runApply(ctx, c, []string{name}, o, stdout, stderr); err != nil {
				errs = append(errs, err)
				// Only a build that ran and wasn't healthy waits for a newer
				// one (or a person's apply --update-lock); one that failed
				// to pull, say on a network outage, is tried next round.
				if !errors.Is(err, deploy.ErrRolledBack) {
					continue
				}
				if _, rerr := notifiedOnce(e.stateDir, name+" (rejected)", builds); rerr != nil {
					fmt.Fprintf(stderr, "%s: ⚠ %v\n", name, rerr)
				}
				const why = "this build wasn't healthy here and was rolled back; a newer build is tried by itself"
				if first, _ := notifiedOnce(e.stateDir, name+" (waiting)", summary+" "+builds); first {
					e.emit(n, stdout, notify.Event{Name: "update.waiting", Severity: notify.Warning, Stack: name,
						Title: name + " has updates waiting", Message: summary + "; waiting: " + why})
				}
				continue
			}
			commitAPIApply(c, name, "automatic updates", stdout)
			e.emit(n, stdout, notify.Event{Name: "update.applied", Severity: notify.Info, Stack: name, Title: name + " updated", Message: summary})
		}
	}
	return errors.Join(errs...)
}

// startUpdates is POST /api/v1/updates/run: updates apply as a job.
func startUpdates(ctx context.Context, c common, now bool, by string) (func(io.Writer) error, error) {
	if !apiMu.TryLock() {
		return nil, api.ErrBusy
	}
	return func(log io.Writer) error {
		defer apiMu.Unlock()
		fmt.Fprintf(log, "updates, requested by %s over the API\n", by)
		return runUpdates(ctx, c, nil, now, applyWait, log, log)
	}, nil
}
