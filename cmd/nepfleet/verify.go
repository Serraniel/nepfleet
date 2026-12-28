// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/Serraniel/nepfleet/internal/api"
	"github.com/Serraniel/nepfleet/internal/deploy"
	"github.com/Serraniel/nepfleet/internal/fleet"
)

// verifyReport is what nepfleet verify found, as --json prints it.
type verifyReport struct {
	Host      string    `json:"host"`
	CheckedAt time.Time `json:"checkedAt"`
	Commit    string    `json:"commit,omitempty"`
	// Dirty: the repository has uncommitted changes, which were compared too.
	Dirty  bool          `json:"dirty,omitempty"`
	Clean  bool          `json:"clean"`
	Stacks []stackReport `json:"stacks"`
	// Strays run from this state directory, but the repository has no such stack.
	Strays []string `json:"strays,omitempty"`
	// Errors are the integrations (Caddy, Homepage, Uptime Kuma) that
	// couldn't be asked whether they acted on the stacks' labels.
	Errors []string `json:"errors,omitempty"`
}

type stackReport struct {
	Stack    string           `json:"stack"`
	Mode     string           `json:"mode"`
	Clean    bool             `json:"clean"`
	Findings []deploy.Finding `json:"findings,omitempty"`
	// Error is why the stack couldn't be compared. It isn't clean then.
	Error string `json:"error,omitempty"`
	err   error
}

// errDrift makes verify exit non-zero; the report has said what differs.
var errDrift = errors.New("the fleet differs from its repository")

// errUnchecked: nothing that was checked differs, but not everything could
// be checked. It exits 1 as well, as verify can't say the fleet is clean.
var errUnchecked = errors.New("nothing that was checked differs from the repository, but not everything could be checked")

func cmdVerify(args []string, stdout, stderr io.Writer) error {
	var c common
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c.register(fs)
	asJSON := fs.Bool("json", false, "print the report as JSON")
	maxRestarts := fs.Int("max-restarts", 5, "report a container that restarted more often than this since it was created")
	if err := fs.Parse(args); err != nil {
		return err
	}
	e, err := c.open()
	if err != nil {
		return err
	}
	rep, err := e.verify(context.Background(), deploy.Docker{}, fs.Args(), deploy.VerifyOptions{MaxRestarts: *maxRestarts})
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			return err
		}
	} else {
		printVerify(stdout, rep)
	}
	return rep.outcome()
}

// verify compares the named stacks, or all of this host, with what Docker
// runs. A stack that can't be compared is reported and doesn't stop the others.
func (e *env) verify(ctx context.Context, r deploy.Runner, names []string, o deploy.VerifyOptions) (*verifyReport, error) {
	stacks, err := e.stacks(names)
	if err != nil {
		return nil, err
	}
	rep := &verifyReport{Host: e.host, CheckedAt: time.Now().UTC().Truncate(time.Second), Stacks: []stackReport{}}
	rep.Commit, rep.Dirty = gitRevision(e.fleetDir)
	labels := map[string]map[string]map[string]string{}
	for _, s := range stacks {
		sr := stackReport{Stack: s.Metadata.Name, Mode: s.Spec.Mode}
		if sr.Findings, labels[sr.Stack], err = e.verifyStack(ctx, r, s, o); err != nil {
			sr.Error, sr.err = err.Error(), err
		}
		rep.Stacks = append(rep.Stacks, sr)
	}
	asked, failed, err := e.verifyIntegrations(ctx, r, labels)
	if err != nil {
		return nil, err
	}
	rep.Errors = failed
	rep.Clean = len(failed) == 0
	for i := range rep.Stacks {
		sr := &rep.Stacks[i]
		sr.Findings = append(sr.Findings, asked[sr.Stack]...)
		sr.Clean = sr.Error == "" && len(sr.Findings) == 0
		rep.Clean = rep.Clean && sr.Clean
	}
	if len(names) > 0 {
		return rep, nil
	}
	all, err := e.fleet.Stacks()
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, s := range all {
		known[s.Metadata.Name] = true
	}
	if rep.Strays, err = deploy.Strays(ctx, r, e.stateDir, known); err != nil {
		return nil, err
	}
	rep.Clean = rep.Clean && len(rep.Strays) == 0
	return rep, nil
}

// verifyAPI is verify for one stack over the API.
func verifyAPI(ctx context.Context, c common, stack string) (*api.StackVerify, error) {
	if !apiMu.TryLock() {
		return nil, api.ErrBusy
	}
	defer apiMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := withStack(c, stack, func(e *env, s *fleet.Stack) (any, error) {
		if s.Spec.Target != e.host && s.Spec.Target != "local" {
			return nil, &api.UnplannableError{Reason: "the stack belongs on " + s.Spec.Target + ", and this server only sees " + e.host}
		}
		rep, err := e.verify(ctx, deploy.Docker{}, []string{stack}, deploy.VerifyOptions{MaxRestarts: 5})
		if err != nil {
			return nil, err
		}
		sr := rep.Stacks[0]
		if sr.err != nil {
			return nil, unplannable(e, s, sr.err)
		}
		v := &api.StackVerify{Stack: stack, CheckedAt: rep.CheckedAt, Commit: rep.Commit, Dirty: rep.Dirty,
			Clean: rep.Clean, Findings: []api.VerifyFinding{}}
		for _, msg := range rep.Errors {
			v.Unchecked = append(v.Unchecked, publicReason(e, errors.New(msg)))
		}
		for _, f := range sr.Findings {
			v.Findings = append(v.Findings, api.VerifyFinding{Service: f.Service, Kind: f.Kind, Detail: f.Detail})
		}
		return v, nil
	})
	if err != nil {
		return nil, err
	}
	return out.(*api.StackVerify), nil
}

// verifyStack also returns the labels of the stack's services, when it runs.
func (e *env) verifyStack(ctx context.Context, r deploy.Runner, s *fleet.Stack, o deploy.VerifyOptions) ([]deploy.Finding, map[string]map[string]string, error) {
	p, err := e.prepare(s)
	if err != nil {
		return nil, nil, err
	}
	found, labels, err := deploy.Verify(ctx, r, p.plan.Stack, p.plan.Mode, p.plan.Dir, p.out, p.lock.Images, o)
	if err != nil {
		return nil, nil, err
	}
	if len(found) == 1 && found[0].Kind == deploy.FindingMissing && found[0].Service == "" {
		return found, nil, nil // nothing runs: its files and labels don't matter
	}
	if err := e.planSignOn(ctx, p); err != nil {
		return nil, nil, err
	}
	return append(fileFindings(p.plan), found...), labels, nil
}

// fileFindings are the plan's changes. It compares images with the last
// apply's record; what runs has been compared already. A stack that runs
// but has no record and none of its files lost NepFleet's state, which is
// derived (D14): the files are written again, so that is no drift.
func fileFindings(p *deploy.Plan) []deploy.Finding {
	if p.First && !slices.ContainsFunc(p.Changes, func(c deploy.Change) bool {
		return !strings.HasPrefix(c.Path, "image ") && c.Kind != deploy.Added
	}) {
		return nil
	}
	var out []deploy.Finding
	for _, c := range p.Changes {
		if strings.HasPrefix(c.Path, "image ") {
			continue
		}
		detail := c.Path + " differs from the repository's"
		switch c.Kind {
		case deploy.Added:
			detail = c.Path + " is missing"
		case deploy.Removed:
			detail = c.Path + " isn't in the repository any more"
		}
		out = append(out, deploy.Finding{Kind: deploy.FindingFile, Detail: detail})
	}
	return out
}

func printVerify(w io.Writer, rep *verifyReport) {
	for _, s := range rep.Stacks {
		if s.Clean {
			fmt.Fprintf(w, "✓ %s\n", s.Stack)
			continue
		}
		fmt.Fprintf(w, "✗ %s\n", s.Stack)
		if s.Error != "" {
			fmt.Fprintf(w, "    couldn't compare it: %s\n", strings.ReplaceAll(s.Error, "\n", "\n    "))
		}
		for _, f := range s.Findings {
			where := ""
			if f.Service != "" {
				where = f.Service + ": "
			}
			fmt.Fprintf(w, "    %-8s %s%s\n", f.Kind, where, f.Detail)
		}
	}
	for _, name := range rep.Strays {
		fmt.Fprintf(w, "✗ %s runs here, but the repository has no such stack\n", name)
	}
	for _, msg := range rep.Errors {
		fmt.Fprintf(w, "✗ %s\n", msg)
	}
	at := "the repository"
	if rep.Commit != "" {
		at = "commit " + rep.Commit[:min(12, len(rep.Commit))]
		if rep.Dirty {
			at += " with uncommitted changes"
		}
	}
	drifted, unchecked := rep.counts()
	n := len(rep.Stacks)
	var parts []string
	switch {
	case drifted > 0:
		parts = append(parts, fmt.Sprintf("%d of %d stacks differ from %s", drifted, n, at))
	case unchecked > 0:
		parts = append(parts, fmt.Sprintf("%d of %d stacks run as %s says", n-unchecked, n, at))
	default:
		parts = append(parts, fmt.Sprintf("%d stacks run as %s says", n, at))
	}
	if unchecked > 0 {
		parts = append(parts, fmt.Sprintf("%d couldn't be compared", unchecked))
	}
	if k := len(rep.Strays); k > 0 {
		parts = append(parts, fmt.Sprintf("%d not in it", k))
	}
	switch k := len(rep.Errors); k {
	case 0:
	case 1:
		parts = append(parts, "1 check couldn't run")
	default:
		parts = append(parts, fmt.Sprintf("%d checks couldn't run", k))
	}
	fmt.Fprintf(w, "\n%s\n", strings.Join(parts, "; "))
}

// counts are the stacks that differ and those that couldn't be compared.
func (rep *verifyReport) counts() (drifted, unchecked int) {
	for _, s := range rep.Stacks {
		switch {
		case len(s.Findings) > 0:
			drifted++
		case s.Error != "":
			unchecked++
		}
	}
	return drifted, unchecked
}

// outcome is verify's error: drift when something differs or runs without
// a stack, errUnchecked when only some checks couldn't run. Both exit 1.
func (rep *verifyReport) outcome() error {
	if rep.Clean {
		return nil
	}
	if drifted, _ := rep.counts(); drifted > 0 || len(rep.Strays) > 0 {
		return errDrift
	}
	return errUnchecked
}
