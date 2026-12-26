// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Serraniel/nepfleet/internal/deploy"
	"github.com/Serraniel/nepfleet/internal/fleet"
	"github.com/Serraniel/nepfleet/internal/notify"
)

// driftRecheck is how long drift has to last before the loop repairs it: a
// container neptide is replacing right now is missing for a moment.
const driftRecheck = time.Minute

// findingLines lists findings, one per line.
func findingLines(found []deploy.Finding) string {
	var b strings.Builder
	for _, f := range found {
		b.WriteString("  ")
		if f.Service != "" {
			b.WriteString(f.Service + ": ")
		}
		b.WriteString(f.Detail + "\n")
	}
	return b.String()
}

// repairStack repairs a stack and checks that it helped.
func repairStack(ctx context.Context, p *prepared, fix []deploy.Finding, wait time.Duration) error {
	pl := p.plan
	if err := deploy.Repair(ctx, deploy.Docker{}, pl.Stack, pl.Mode, pl.Dir, p.out, p.lock.Images, fix, wait); err != nil {
		return errors.New(string(p.out.MaskSecrets([]byte(err.Error()))))
	}
	found, _, err := deploy.Verify(ctx, deploy.Docker{}, pl.Stack, pl.Mode, pl.Dir, p.out, p.lock.Images, deploy.VerifyOptions{})
	if err != nil {
		return err
	}
	if left := deploy.Repairable(found); len(left) > 0 {
		return fmt.Errorf("it still differs from the repository after the repair:\n%s", findingLines(left))
	}
	return nil
}

// drift looks at a stack whose files match the repository, or that has no
// record of an apply here, and compares it with what Docker runs.
func (r *reconciler) drift(ctx context.Context, e *env, s *fleet.Stack, p *prepared) {
	name := s.Metadata.Name
	pl := p.plan
	found, _, err := deploy.Verify(ctx, deploy.Docker{}, name, pl.Mode, pl.Dir, p.out, p.lock.Images, deploy.VerifyOptions{})
	if err != nil {
		fmt.Fprintf(r.log, "reconcile: %s: comparing it with what runs: %v\n", name, err)
		return
	}
	if pl.First {
		r.unrecorded(e, p, found)
		return
	}
	fix := deploy.Repairable(found)
	if len(fix) == 0 {
		r.release(name)
		r.release(name + "#drift")
		return
	}
	key := "drift:" + findingLines(fix)
	if r.isHeld(name, key) {
		return // repairing it didn't help
	}
	if !r.isHeld(name+"#drift", key) {
		r.holdQuiet(name+"#drift", key)
		time.AfterFunc(driftRecheck, r.Now)
		return
	}
	r.release(name + "#drift")
	fmt.Fprintf(r.log, "reconcile: repairing %s\n", name)
	// runApply repairs it and announces how that went.
	if err := runApply(ctx, r.c, []string{name}, applyOptions{yes: true, wait: applyWait, check: func(pl *deploy.Plan) error {
		if !pl.Empty() {
			return errNeedsPerson // changed meanwhile: the next round sees it
		}
		return nil
	}}, r.log, r.log); err != nil {
		if !errors.Is(err, errNeedsPerson) {
			r.holdQuiet(name, key)
			fmt.Fprintf(r.log, "reconcile: %s: %v\n", name, err)
		}
		return
	}
	r.release(name)
}

// unrecorded handles a stack this installation has no record of applying.
// Never applied: creating a stack is a person's step. But when it runs, the
// record was lost, and without one the loop would ignore the stack for good.
func (r *reconciler) unrecorded(e *env, p *prepared, found []deploy.Finding) {
	name := p.plan.Stack
	if len(found) == 1 && found[0].Kind == deploy.FindingMissing && found[0].Service == "" {
		r.release(name)
		return
	}
	// What runs is what the repository says when nothing but its health differs.
	differs := slices.DeleteFunc(slices.Clone(found), func(f deploy.Finding) bool { return f.Kind == deploy.FindingHealth })
	if len(p.out.Generated) > 0 {
		differs = append(differs, deploy.Finding{Kind: deploy.FindingConfig, Detail: "secrets the repository doesn't have"})
	}
	if p.plan.MigrationError != "" {
		// Recording it at the repository's version would skip a migration.
		r.hold(e, name, "unrecorded:"+p.plan.MigrationError, notify.Event{Name: "apply.pending", Severity: notify.Warning, Stack: name,
			Title: name + " waits for you", Message: p.plan.MigrationError})
		return
	}
	if len(differs) == 0 {
		release, err := lockStack(e.stateDir, name)
		if err != nil {
			return // being applied
		}
		defer release()
		if err := recordRunning(p, p.lock.Images); err != nil {
			fmt.Fprintf(r.log, "reconcile: %v\n", err)
			return
		}
		fmt.Fprintf(r.log, "reconcile: %s runs as the repository says, but had no record here: recorded it\n", name)
		r.release(name)
		return
	}
	lines := findingLines(differs)
	r.hold(e, name, "unrecorded:"+lines, notify.Event{Name: "apply.pending", Severity: notify.Warning, Stack: name,
		Title:   name + " waits for you",
		Message: "It runs, but NepFleet has no record of applying it here, and it isn't what the repository says: review its plan and apply it.\n" + lines})
}
