// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/api"
)

func TestProblemStore(t *testing.T) {
	p := &problemStore{plan: map[string]problemEntry{}, update: map[string]problemEntry{}}
	missing := []api.StackProblem{{Kind: api.ProblemMissingInput, Message: "m"}}
	blocked := []api.StackProblem{{Kind: api.ProblemUpdateBlocked, Message: "b"}}
	p.setPlan("/s", "f1", missing)
	p.setUpdate("/s", "f1", blocked)
	if got := p.get("/s", "f1"); len(got) != 2 || got[0].Kind != api.ProblemMissingInput || got[1].Kind != api.ProblemUpdateBlocked {
		t.Errorf("both: %+v", got)
	}
	// The files changed: nothing until the next look.
	if got := p.get("/s", "f2"); got != nil {
		t.Errorf("stale: %+v", got)
	}
	// A plan that works clears its own kinds, not a waiting update.
	p.setPlan("/s", "f1", nil)
	if got := p.get("/s", "f1"); !reflect.DeepEqual(got, blocked) {
		t.Errorf("after a good plan: %+v", got)
	}
	if got := p.get("/other", "f1"); got != nil {
		t.Errorf("other stack: %+v", got)
	}
}

func TestStackFingerprint(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "stack.yaml")
	if err := os.WriteFile(file, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := stackFingerprint(dir)
	if a == "" || a != stackFingerprint(dir) {
		t.Fatal("not stable")
	}
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(file, later, later); err != nil {
		t.Fatal(err)
	}
	if stackFingerprint(dir) == a {
		t.Error("a changed file must change it")
	}
	if stackFingerprint(filepath.Join(dir, "gone")) != "" {
		t.Error("a missing directory has none")
	}
}

// The case from the issue: stack sure's template now asks for ADMIN_EMAIL,
// which it has no value for. The reconcile round finds it, manual or auto,
// and the Stacks list says so until the value is set.
func TestStackProblemsMissingInput(t *testing.T) {
	for _, apply := range []string{"manual", "auto"} {
		t.Run(apply, func(t *testing.T) {
			c, dir := newStackFleet(t)
			if _, err := newStackAPI(c, api.NewStack{Template: "hello", Source: "local", Name: "sure", Values: map[string]string{"GREETING": "hi"}}, "Ada"); err != nil {
				t.Fatal(err)
			}
			stackFile := filepath.Join(dir, "stacks", "sure", "stack.yaml")
			raw, err := os.ReadFile(stackFile) //nolint:gosec // the test's fleet
			if err != nil {
				t.Fatal(err)
			}
			if apply == "manual" { // new stacks are auto
				if !strings.Contains(string(raw), "apply: auto") {
					t.Fatalf("stack.yaml:\n%s", raw)
				}
				if err := os.WriteFile(stackFile, []byte(strings.Replace(string(raw), "apply: auto", "apply: manual", 1)), 0o600); err != nil {
					t.Fatal(err)
				}
				tgit(t, dir, "commit", "-qam", "manual", "--no-verify")
			}
			addTemplateInput(t, c, "    - name: ADMIN_EMAIL\n      type: email\n      title: Admin e-mail\n      required: true\n")

			var log bytes.Buffer
			r := newReconciler(c, reconcileEvery, &log)
			if !r.once(context.Background()) {
				t.Fatal("busy")
			}
			want := []api.StackProblem{{
				Kind:    api.ProblemMissingInput,
				Message: "Required inputs without a value: Admin e-mail (ADMIN_EMAIL)",
				Inputs:  []api.ProblemInput{{Name: "ADMIN_EMAIL", Title: "Admin e-mail"}},
			}}
			if got := problemsOf(t, c, dir, "sure"); !reflect.DeepEqual(got, want) {
				t.Fatalf("problems: %+v\n%s", got, log.String())
			}

			if _, err := setInputsAPI(context.Background(), c, "sure", map[string]string{"ADMIN_EMAIL": "admin@example.test"}, "Ada"); err != nil {
				t.Fatal(err)
			}
			// The files changed: dropped at once, before the next round looks.
			if got := problemsOf(t, c, dir, "sure"); got != nil {
				t.Fatalf("after setting it: %+v", got)
			}
			r.once(context.Background())
			if got := problemsOf(t, c, dir, "sure"); got != nil {
				t.Fatalf("after the next round: %+v\n%s", got, log.String())
			}
		})
	}
}

// A template that can't be loaded is a template problem.
func TestStackProblemsTemplate(t *testing.T) {
	c, dir := newStackFleet(t)
	if _, err := newStackAPI(c, api.NewStack{Template: "hello", Source: "local", Name: "sure", Values: map[string]string{"GREETING": "hi"}}, "Ada"); err != nil {
		t.Fatal(err)
	}
	tplFile := templateFile(t, c)
	if err := os.WriteFile(tplFile, []byte("apiVersion: nepfleet/v1alpha1\nkind: Template\nspec: [broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newReconciler(c, reconcileEvery, &bytes.Buffer{})
	r.once(context.Background())
	got := problemsOf(t, c, dir, "sure")
	if len(got) != 1 || got[0].Kind != api.ProblemTemplate || got[0].Message == "" {
		t.Fatalf("problems: %+v", got)
	}
}

func templateFile(t *testing.T, c common) string {
	t.Helper()
	e, err := c.open()
	if err != nil {
		t.Fatal(err)
	}
	for _, ts := range e.fleet.Spec.TemplateSources {
		if ts.Name == "local" {
			return filepath.Join(ts.Path, "apps", "hello", "template.yaml")
		}
	}
	t.Fatal("no local template source")
	return ""
}

// addTemplateInput adds an input to the hello template, before LEVEL.
func addTemplateInput(t *testing.T, c common, input string) {
	t.Helper()
	tplFile := templateFile(t, c)
	raw, err := os.ReadFile(tplFile) //nolint:gosec // the test's template
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tplFile, []byte(strings.Replace(string(raw), "    - name: LEVEL\n", input+"    - name: LEVEL\n", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func problemsOf(t *testing.T, c common, dir, stack string) []api.StackProblem {
	t.Helper()
	infos, err := stackInfos(dir, c.host, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, si := range infos {
		if si.Name == stack {
			return si.Problems
		}
	}
	t.Fatalf("no stack %s", stack)
	return nil
}
