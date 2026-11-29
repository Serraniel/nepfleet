// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/Serraniel/nepfleet/internal/api"
	"github.com/Serraniel/nepfleet/internal/fleet"
	"github.com/Serraniel/nepfleet/internal/render"
)

// A stack's problems are what keeps it from being planned or updated: a
// required input without a value, a template this NepFleet can't use. They
// come from the plans the server makes anyway (the reconcile round, a plan
// through the API), so listing stacks plans nothing. Each is kept with a
// fingerprint of the stack's files: once they change, it's dropped until the
// next plan looks again.

// problemStore holds the last problems found per stack directory.
type problemStore struct {
	mu sync.Mutex
	// plan: from planning (missing-input, template, plan).
	plan map[string]problemEntry
	// update: template updates waiting for a person (update-blocked).
	update map[string]problemEntry
}

type problemEntry struct {
	files string
	list  []api.StackProblem
}

// stackProblems is the server's store; a stack's directory is its key, so
// fleets in tests don't meet.
var stackProblems = &problemStore{plan: map[string]problemEntry{}, update: map[string]problemEntry{}}

// setPlan records what planning s found when its files were files.
func (p *problemStore) setPlan(dir, files string, list []api.StackProblem) {
	p.set(p.plan, dir, files, list)
}

// setUpdate records the template update waiting for a person, if any.
func (p *problemStore) setUpdate(dir, files string, list []api.StackProblem) {
	p.set(p.update, dir, files, list)
}

func (p *problemStore) set(m map[string]problemEntry, dir, files string, list []api.StackProblem) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(list) == 0 {
		delete(m, dir)
		return
	}
	m[dir] = problemEntry{files: files, list: list}
}

// get returns the problems recorded for the files as they are now.
func (p *problemStore) get(dir, files string) []api.StackProblem {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []api.StackProblem
	for _, m := range []map[string]problemEntry{p.plan, p.update} {
		if e, ok := m[dir]; ok && e.files == files {
			out = append(out, e.list...)
		}
	}
	return out
}

// stackFingerprint fingerprints a stack's directory: names, sizes and
// modification times, so reading it costs a stat per file. "" when it can't be read.
func stackFingerprint(dir string) string {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00%d\n", rel, info.Size(), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// planProblems says why s can't be planned, from the error planning gave:
// its template can't be loaded, required inputs have no value, or else the
// error itself. None for no error.
func planProblems(e *env, s *fleet.Stack, planErr error) []api.StackProblem {
	if planErr == nil {
		return nil
	}
	if p := templateProblems(e, s); p != nil {
		return p
	}
	// Values that don't fit their inputs are the owner's to fix, and safe to
	// tell; anything else (I/O, decrypting) is said in the server's log only.
	msg := "It can't be planned; the server's log says why."
	var inputErr *render.InputError
	if errors.As(planErr, &inputErr) {
		msg = publicReason(e, planErr)
	}
	return []api.StackProblem{{Kind: api.ProblemPlan, Message: msg}}
}

// unplannable turns a plan error the stack's owner fixes (values that don't
// fit the template's inputs, a template that can't be used) into one the API
// tells, with its problems. Other errors are returned as they are, for the
// server's log.
func unplannable(e *env, s *fleet.Stack, err error) error {
	if err == nil {
		return nil
	}
	probs := planProblems(e, s, err)
	var inputErr *render.InputError
	if !errors.As(err, &inputErr) && (len(probs) == 0 || probs[0].Kind != api.ProblemTemplate) {
		return err
	}
	return &api.UnplannableError{Reason: publicReason(e, err), Problems: probs}
}

// absPath is an absolute path in a message, after a space, quote or bracket.
var absPath = regexp.MustCompile(`(^|[\s"'(\[])/[^\s"':)\]]+`)

// publicReason is an error as a client may read it: one line, without the
// server's paths (the fleet repository's become relative, template clones and
// anything else absolute go).
func publicReason(e *env, err error) string {
	return scrubReason(err, e.fleet.Dir)
}

// detailReason is publicReason with every line of err, run together: for a
// template's problems, whose details are on the lines after the first.
func detailReason(e *env, err error) string {
	return scrubReason(errors.New(strings.Join(strings.Fields(err.Error()), " ")), e.fleet.Dir)
}

func scrubReason(err error, fleetDir string) string {
	dirs := []string{fleetDir}
	if cache, cerr := os.UserCacheDir(); cerr == nil {
		dirs = append(dirs, filepath.Join(cache, "nepfleet", "sources"))
	}
	msg := cleanReason(err, dirs...)
	return absPath.ReplaceAllString(msg, "$1…")
}

// fleetErr tells a fleet repository that doesn't validate (a stack.yaml with
// a mistake, two stacks of one name) apart from one that can't be read: the
// first is its owner's to fix, and the API says why. Reading a file failing
// stays an internal error, for the server's log.
func fleetErr(fleetDir string, err error) error {
	var pe *fs.PathError
	if err == nil || errors.As(err, &pe) {
		return err
	}
	return api.FleetError{Reason: scrubReason(err, fleetDir)}
}

// templateProblems finds what's wrong with s's template or inputs without
// planning: the template can't be loaded, or required inputs have no value.
func templateProblems(e *env, s *fleet.Stack) []api.StackProblem {
	if s.Spec.Template == nil {
		return nil
	}
	tpl, err := e.pinnedTemplate(s)
	if err != nil {
		return []api.StackProblem{{Kind: api.ProblemTemplate, Message: publicReason(e, err)}}
	}
	if tpl == nil {
		return nil
	}
	ins, err := stackInputsOf(e, s, tpl)
	if err != nil {
		return nil // e.g. secrets that can't be read here: planning says so
	}
	var missing []api.ProblemInput
	var names []string
	for _, in := range ins {
		if in.Missing {
			missing = append(missing, api.ProblemInput{Name: in.Name, Title: in.Title})
			names = append(names, inputLabel(in))
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return []api.StackProblem{{
		Kind:    api.ProblemMissingInput,
		Message: "Required inputs without a value: " + strings.Join(names, ", "),
		Inputs:  missing,
	}}
}

func inputLabel(in api.StackInput) string {
	if in.Title != "" {
		return in.Title + " (" + in.Name + ")"
	}
	return in.Name
}
