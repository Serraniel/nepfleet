// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Serraniel/nepfleet/internal/api"
	"github.com/Serraniel/nepfleet/internal/deploy"
	"github.com/Serraniel/nepfleet/internal/template"
)

// removeTestProject removes the containers and networks a test started:
// only those whose compose working directory is in the test's state.
func removeTestProject(t *testing.T, stateDir string) {
	t.Helper()
	out, err := exec.Command("docker", "ps", "-aq", "--filter", "label=com.docker.compose.project.working_dir").Output()
	if err != nil {
		return
	}
	for _, id := range strings.Fields(string(out)) {
		wd, err := exec.Command("docker", "inspect", "-f", `{{index .Config.Labels "com.docker.compose.project.working_dir"}}`, id).Output()
		if err != nil || !strings.HasPrefix(strings.TrimSpace(string(wd)), stateDir) {
			continue
		}
		project, _ := exec.Command("docker", "inspect", "-f", `{{index .Config.Labels "com.docker.compose.project"}}`, id).Output()
		_ = exec.Command("docker", "rm", "-fv", id).Run()
		if p := strings.TrimSpace(string(project)); p != "" {
			_ = exec.Command("docker", "network", "rm", p+"_default").Run()
		}
	}
}

func TestNeedsPerson(t *testing.T) {
	if r := needsPerson(&deploy.Plan{}); r != "" {
		t.Errorf("plain: %q", r)
	}
	if r := needsPerson(&deploy.Plan{Destructive: []string{"removes volume data"}}); !strings.Contains(r, "destructive") {
		t.Errorf("destructive: %q", r)
	}
	if r := needsPerson(&deploy.Plan{MigrationError: "no migration path"}); r != "no migration path" {
		t.Errorf("migration error: %q", r)
	}
	if r := needsPerson(&deploy.Plan{Migration: &deploy.PlannedMigration{From: "1.0.0", To: "2.0.0"}}); !strings.Contains(r, "2.0.0") {
		t.Errorf("migration: %q", r)
	}
	a := planKey(&deploy.Plan{Changes: []deploy.Change{{Path: ".env", Kind: "changed", Diff: "+A=1"}}})
	b := planKey(&deploy.Plan{Changes: []deploy.Change{{Path: ".env", Kind: "changed", Diff: "+A=2"}}})
	if a == b || a != planKey(&deploy.Plan{Changes: []deploy.Change{{Path: ".env", Kind: "changed", Diff: "+A=1"}}}) {
		t.Error("planKey must follow the changes")
	}
}

// An auto stack whose files changed without a commit is applied; a manual
// one isn't; a stack never applied is left to a person.
func TestReconcile(t *testing.T) {
	c, dir, _ := rollbackFleet(t)
	stackFile := filepath.Join(dir, "stacks", "web", "stack.yaml")
	setApply := func(mode string) {
		t.Helper()
		y := "apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: web}\nspec: {target: local, apply: " + mode + "}\n"
		if err := os.WriteFile(stackFile, []byte(y), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var log bytes.Buffer
	r := newReconciler(c, reconcileEvery, &log)
	ctx := context.Background()

	// Never applied: nothing happens, even on auto.
	setApply("auto")
	if !r.once(ctx) {
		t.Fatal("busy")
	}
	if strings.Contains(log.String(), "applying web") {
		t.Fatalf("a stack never applied was applied:\n%s", log.String())
	}

	// Applied once by a person, then the compose file changes.
	t.Cleanup(func() { removeTestProject(t, c.stateDir) })
	if err := runApply(ctx, c, []string{"web"}, applyOptions{yes: true, wait: applyWait}, &log, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	compose := filepath.Join(dir, "stacks", "web", "compose.yaml")
	if err := os.WriteFile(compose, []byte("services:\n  web:\n    image: nginx:1.29-alpine\n    environment: {GREETING: hi}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	setApply("manual")
	log.Reset()
	r.once(ctx)
	if strings.Contains(log.String(), "applying web") {
		t.Fatalf("a manual stack was applied:\n%s", log.String())
	}

	setApply("auto")
	log.Reset()
	r.once(ctx)
	if !strings.Contains(log.String(), "applying web") || !strings.Contains(log.String(), "applied and healthy") {
		t.Fatalf("auto stack not applied:\n%s", log.String())
	}
	// Nothing left: the next round does nothing.
	log.Reset()
	r.once(ctx)
	if strings.Contains(log.String(), "applying") {
		t.Errorf("applied twice:\n%s", log.String())
	}
}

// After a NepFleet update renders an auto stack differently, with nothing
// changed in the fleet repository, the next round applies it. Built-ins the
// stack doesn't use are no change at all.
func TestReconcileRenderChange(t *testing.T) {
	c, dir, _ := rollbackFleet(t)
	st := filepath.Join(dir, "stacks", "web")
	for name, y := range map[string]string{
		"stack.yaml":   "apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: web}\nspec: {target: local, apply: auto}\n",
		"compose.yaml": "services:\n  web:\n    image: nginx:1.29-alpine\n    environment: {STACK: '${NEPFLEET_STACK}'}\n",
	} {
		if err := os.WriteFile(filepath.Join(st, name), []byte(y), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tgit(t, dir, "commit", "-qam", "auto", "--no-verify")
	var log bytes.Buffer
	ctx := context.Background()
	t.Cleanup(func() { removeTestProject(t, c.stateDir) })
	if err := runApply(ctx, c, []string{"web"}, applyOptions{yes: true, wait: applyWait}, &log, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	envFile := filepath.Join(deploy.StackDir(c.stateDir, "web"), ".env")
	rendered, err := os.ReadFile(envFile) //nolint:gosec // the test's state
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rendered), "NEPFLEET_API_URL") {
		t.Fatalf("an unused built-in was written:\n%s", rendered)
	}
	r := newReconciler(c, reconcileEvery, &log)

	// An older NepFleet wrote every built-in: not a change.
	if err := os.WriteFile(envFile, append(rendered, "NEPFLEET_API_URL='http://nepfleet:7480'\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	log.Reset()
	r.once(ctx)
	if strings.Contains(log.String(), "applying web") {
		t.Fatalf("unused built-ins were applied:\n%s", log.String())
	}

	// It rendered a used one differently: applied.
	old := strings.Replace(string(rendered), "NEPFLEET_STACK='web'", "NEPFLEET_STACK='old'", 1)
	if old == string(rendered) {
		t.Fatalf("NEPFLEET_STACK not in .env:\n%s", rendered)
	}
	if err := os.WriteFile(envFile, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	log.Reset()
	r.once(ctx)
	if !strings.Contains(log.String(), "applying web") || !strings.Contains(log.String(), "applied and healthy") {
		t.Fatalf("a render change was not applied:\n%s", log.String())
	}
	if now, _ := os.ReadFile(envFile); string(now) != string(rendered) { //nolint:gosec // the test's state
		t.Errorf(".env after apply:\n%s", now)
	}
}

func TestSetTemplateVersion(t *testing.T) {
	raw := "apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: web}\nspec:\n  target: local\n  # which template\n  template:\n    source: official\n    name: caddy\n    version: 0.2.0\n"
	out, err := setTemplateVersion([]byte(raw), "0.3.1")
	if err != nil || !strings.Contains(string(out), "version: 0.3.1") || !strings.Contains(string(out), "# which template") || strings.Contains(string(out), "0.2.0") {
		t.Errorf("%s %v", out, err)
	}
}

// An auto stack moves to a newer template of the same major by itself, and
// is applied with it; a new major version is only announced.
// A source whose template needs a newer NepFleet: the stack stays where it
// is, and that is said once, not per stack and check.
func TestReconcileTemplateNeedsNewer(t *testing.T) {
	c, dir := newStackFleet(t)
	for _, name := range []string{"greeter", "hallo"} {
		if _, err := newStackAPI(c, api.NewStack{Template: "hello", Source: "local", Name: name, Values: map[string]string{"GREETING": "hi"}}, "Ada"); err != nil {
			t.Fatal(err)
		}
	}
	// One planned (auto), one not (manual).
	path := filepath.Join(dir, "stacks", "hallo", "stack.yaml")
	raw, err := os.ReadFile(path) //nolint:gosec // the test's fleet
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "apply: auto") {
		t.Fatalf("stack.yaml: %s", raw)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(raw), "apply: auto", "apply: manual", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	tgit(t, dir, "add", "-A")
	tgit(t, dir, "commit", "-qm", "manual", "--no-verify")
	e, err := c.open()
	if err != nil {
		t.Fatal(err)
	}
	src := ""
	for _, ts := range e.fleet.Spec.TemplateSources {
		if ts.Name == "local" {
			src = ts.Path
		}
	}
	tplFile := filepath.Join(src, "apps", "hello", "template.yaml")
	raw, err = os.ReadFile(tplFile) //nolint:gosec // the test's template
	if err != nil {
		t.Fatal(err)
	}
	newer := strings.Replace(string(raw), "  version: 0.1.0\n", "  version: 0.2.0\n  requires: {nepfleet: \">=99.0.0\"}\n  future: {x: 1}\n", 1)
	if err := os.WriteFile(tplFile, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	var log bytes.Buffer
	r := newReconciler(c, reconcileEvery, &log)
	r.once(ctx)
	r.once(ctx)
	want := "hello 0.2.0 needs NepFleet 99.0.0 or newer; this is " + template.NepFleetVersion + ". Update NepFleet to get it."
	if n := strings.Count(log.String(), want); n != 1 {
		t.Errorf("said %d times, want once:\n%s", n, log.String())
	}
	if strings.Contains(log.String(), "template:") || strings.Contains(log.String(), "→") {
		t.Errorf("an error or a move:\n%s", log.String())
	}
	evs, err := eventStore(c.stateDir).After(0, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Name != "update.available" || evs[0].Message != want {
		t.Errorf("events: %+v", evs)
	}
	for _, name := range []string{"greeter", "hallo"} {
		s, err := e.fleet.LoadStack(name)
		if err != nil {
			t.Fatal(err)
		}
		if s.Spec.Template.Version != "0.1.0" {
			t.Errorf("%s moved to %s", name, s.Spec.Template.Version)
		}
		if p := stackProblems.get(s.Dir, stackFingerprint(s.Dir)); !strings.Contains(fmt.Sprint(p), want) {
			t.Errorf("%s: problems %+v", name, p)
		}
	}

	// The update checks say nothing more.
	log.Reset()
	if err := runUpdates(ctx, c, nil, false, applyWait, &log, &log); err != nil {
		t.Errorf("updates: %v\n%s", err, log.String())
	}
	if strings.Contains(log.String(), "needs NepFleet") {
		t.Errorf("said again:\n%s", log.String())
	}
}

// Taking updates (--update-lock) from a git source whose template moved to
// one this NepFleet can't run keeps the pinned commit, and the plan says why.
func TestUpdateLockKeepsPinForNewerNepFleet(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	c, dir := newStackFleet(t)
	c.offline = false // clones the source, a local repository
	fy := filepath.Join(dir, "fleet.yaml")
	raw, err := os.ReadFile(fy) //nolint:gosec // the test's fleet
	if err != nil {
		t.Fatal(err)
	}
	src := regexp.MustCompile(`(?m)^      path: (.*)$`).FindStringSubmatch(string(raw))
	if src == nil {
		t.Fatalf("fleet.yaml: %s", raw)
	}
	tgit(t, src[1], "init", "-q", "-b", "main")
	tgit(t, src[1], "add", "-A")
	tgit(t, src[1], "commit", "-qm", "hello 0.1.0")
	// The same templates, as a git source: commits are pinned.
	if err := os.WriteFile(fy, []byte(strings.Replace(string(raw), "      path: "+src[1], "      url: "+src[1], 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	tgit(t, dir, "commit", "-qam", "git source", "--no-verify")
	if _, err := newStackAPI(c, api.NewStack{Template: "hello", Source: "local", Name: "greeter", Values: map[string]string{"GREETING": "hi"}}, "Ada"); err != nil {
		t.Fatal(err)
	}
	e, err := c.open()
	if err != nil {
		t.Fatal(err)
	}
	s, err := e.fleet.LoadStack("greeter")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.prepare(s)
	if err != nil || p.pin == nil {
		t.Fatalf("prepare: %v, pin %+v", err, p)
	}
	if err := savePin(s.Dir, p.pin); err != nil {
		t.Fatal(err)
	}
	first := *p.pin

	tplFile := filepath.Join(src[1], "apps", "hello", "template.yaml")
	tpl, err := os.ReadFile(tplFile) //nolint:gosec // the test's template
	if err != nil {
		t.Fatal(err)
	}
	newer := strings.Replace(string(tpl), "  version: 0.1.0\n", "  version: 0.2.0\n  requires: {nepfleet: \">=99.0.0\"}\n", 1)
	if err := os.WriteFile(tplFile, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	tgit(t, src[1], "commit", "-qam", "hello 0.2.0")

	e, err = c.open()
	if err != nil {
		t.Fatal(err)
	}
	e.updateLock = true
	p, err = e.prepare(s)
	if err != nil {
		t.Fatalf("update-lock: %v", err)
	}
	want := "hello 0.2.0 needs NepFleet 99.0.0 or newer; this is " + template.NepFleetVersion + ". Update NepFleet to get it."
	if p.pin == nil || *p.pin != first || p.pinMoved || p.tpl.Spec.Version != "0.1.0" || p.plan.TemplateHeld != want {
		t.Fatalf("pin %+v (moved %v), version %s, held %q", p.pin, p.pinMoved, p.tpl.Spec.Version, p.plan.TemplateHeld)
	}
	var out bytes.Buffer
	printPlan(&out, p.plan)
	if !strings.Contains(out.String(), "template stays at its pin: "+want) {
		t.Errorf("plan output:\n%s", out.String())
	}

	// Without --update-lock nothing is held: the pin is what it renders.
	e.updateLock = false
	if p, err = e.prepare(s); err != nil || p.plan.TemplateHeld != "" {
		t.Errorf("pinned: %v, held %q", err, p.plan.TemplateHeld)
	}

	// A newest template that doesn't validate at all keeps the pin too.
	broken := strings.Replace(string(tpl), "  version: 0.1.0\n", "  version: 0.3.0\n", 1) + "  futur: {x: 1}\n"
	if err := os.WriteFile(tplFile, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	tgit(t, src[1], "commit", "-qam", "hello 0.3.0, broken")
	if e, err = c.open(); err != nil {
		t.Fatal(err)
	}
	e.updateLock = true
	p, err = e.prepare(s)
	if err != nil || *p.pin != first || p.tpl.Spec.Version != "0.1.0" ||
		!strings.HasPrefix(p.plan.TemplateHeld, "the source's template can't be used: ") || !strings.Contains(p.plan.TemplateHeld, "field futur") ||
		strings.Contains(p.plan.TemplateHeld, src[1]) {
		t.Errorf("broken: %v, held %q", err, p.plan.TemplateHeld)
	}
	// Reconcile: the stack stays on its pin, and its problems say why.
	var log bytes.Buffer
	r := newReconciler(c, reconcileEvery, &log)
	moved, blocked, err := r.templateMove(e, s, false)
	if moved || err != nil || !strings.HasPrefix(blocked, "The hello template in source local can't be used, so the stack stays on 0.1.0: ") ||
		!strings.Contains(blocked, "field futur") || strings.Contains(blocked, src[1]) {
		t.Errorf("reconcile: %v %v %q", moved, err, blocked)
	}
}

// A source whose template doesn't validate (a typo, to a build from main):
// the stack stays, its problems say why, and nothing is announced.
func TestReconcileBrokenTemplate(t *testing.T) {
	c, dir := newStackFleet(t)
	if _, err := newStackAPI(c, api.NewStack{Template: "hello", Source: "local", Name: "greeter", Values: map[string]string{"GREETING": "hi"}}, "Ada"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "stacks", "greeter", "stack.yaml")
	raw, err := os.ReadFile(path) //nolint:gosec // the test's fleet
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(raw), "apply: auto", "apply: manual", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	tgit(t, dir, "commit", "-qam", "manual", "--no-verify")
	e, err := c.open()
	if err != nil {
		t.Fatal(err)
	}
	src := ""
	for _, ts := range e.fleet.Spec.TemplateSources {
		if ts.Name == "local" {
			src = ts.Path
		}
	}
	tplFile := filepath.Join(src, "apps", "hello", "template.yaml")
	tpl, err := os.ReadFile(tplFile) //nolint:gosec // the test's template
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.Replace(string(tpl), "  version: 0.1.0\n", "  version: 0.2.0\n", 1) + "  futur: {x: 1}\n"
	if err := os.WriteFile(tplFile, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}

	var log bytes.Buffer
	r := newReconciler(c, reconcileEvery, &log)
	r.once(context.Background())
	r.once(context.Background())
	if n := strings.Count(log.String(), "greeter: template:"); n != 1 || strings.Contains(log.String(), "needs a newer NepFleet") {
		t.Errorf("logged %d times:\n%s", n, log.String())
	}
	if evs, _ := eventStore(c.stateDir).After(0, 100, nil); len(evs) != 0 {
		t.Errorf("events: %+v", evs)
	}
	s, err := e.fleet.LoadStack("greeter")
	if err != nil {
		t.Fatal(err)
	}
	// A path source has no pin to stay on: it's the stack's template problem.
	if p := stackProblems.get(s.Dir, stackFingerprint(s.Dir)); len(p) != 1 || p[0].Kind != api.ProblemTemplate || p[0].Message == "" {
		t.Errorf("problems: %+v", p)
	}
}

func TestReconcileTemplateUpdate(t *testing.T) {
	c, dir := newStackFleet(t)
	t.Cleanup(func() { removeTestProject(t, c.stateDir) })
	if _, err := newStackAPI(c, api.NewStack{Template: "hello", Source: "local", Name: "greeter", Values: map[string]string{"GREETING": "hi"}}, "Ada"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var log bytes.Buffer
	if err := runApply(ctx, c, []string{"greeter"}, applyOptions{yes: true, wait: applyWait}, &log, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	tgit(t, dir, "add", "-A")
	tgit(t, dir, "commit", "-qm", "applied", "--no-verify", "--allow-empty")

	// The template source gets 0.2.0, which adds a value.
	e, err := c.open()
	if err != nil {
		t.Fatal(err)
	}
	s, err := e.fleet.LoadStack("greeter")
	if err != nil {
		t.Fatal(err)
	}
	src := ""
	for _, ts := range e.fleet.Spec.TemplateSources {
		if ts.Name == "local" {
			src = ts.Path
		}
	}
	bump := func(version, compose string) {
		t.Helper()
		tplFile := filepath.Join(src, "apps", "hello", "template.yaml")
		raw, err := os.ReadFile(tplFile) //nolint:gosec // the test's template
		if err != nil {
			t.Fatal(err)
		}
		out := regexp.MustCompile(`(?m)^  version: .*$`).ReplaceAllString(string(raw), "  version: "+version)
		if err := os.WriteFile(tplFile, []byte(out), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "apps", "hello", "compose.yaml"), []byte(compose), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bump("0.2.0", "services:\n  web:\n    image: nginx:1.29-alpine\n    environment:\n      GREETING: ${GREETING}\n      LEVEL: ${LEVEL}\n      NEW: \"yes\"\n")
	if s.Spec.Template.Version != "0.1.0" {
		t.Fatalf("pin: %s", s.Spec.Template.Version)
	}

	r := newReconciler(c, reconcileEvery, &log)
	log.Reset()
	r.once(ctx)
	if !strings.Contains(log.String(), "template hello 0.1.0 → 0.2.0") || !strings.Contains(log.String(), "applied and healthy") {
		t.Fatalf("not moved and applied:\n%s", log.String())
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "stacks", "greeter", "stack.yaml")) //nolint:gosec // the test's fleet
	if !strings.Contains(string(raw), "version: 0.2.0") {
		t.Errorf("stack.yaml: %s", raw)
	}
	if got := tgit(t, dir, "log", "--format=%an|%s", "-3"); !strings.Contains(got, "nepfleet|chore(greeter): template hello 0.1.0 → 0.2.0") {
		t.Errorf("commits:\n%s", got)
	}

	// 0.3.0 asks for an input the stack doesn't set: moving would leave a
	// stack that can't be planned, so it waits, says why, and moves once the
	// value is there.
	bump("0.3.0", "services:\n  web:\n    image: nginx:1.29-alpine\n    environment:\n      GREETING: ${GREETING}\n      ADMIN: ${ADMIN}\n")
	tplFile := filepath.Join(src, "apps", "hello", "template.yaml")
	raw, _ = os.ReadFile(tplFile) //nolint:gosec // the test's template
	if err := os.WriteFile(tplFile, []byte(strings.Replace(string(raw), "  inputs:\n", "  inputs:\n    - {name: ADMIN, type: string, title: Admin, required: true}\n", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if e, err = c.open(); err != nil {
		t.Fatal(err)
	}
	if s, err = e.fleet.LoadStack("greeter"); err != nil {
		t.Fatal(err)
	}
	moved, blocked, err := r.templateMove(e, s, false)
	if moved || err != nil || !strings.Contains(blocked, "needs a value for Admin (ADMIN) first") {
		t.Errorf("missing input: moved %v, %v, %q", moved, err, blocked)
	}
	raw, _ = os.ReadFile(filepath.Join(dir, "stacks", "greeter", "stack.yaml")) //nolint:gosec // the test's fleet
	if !strings.Contains(string(raw), "version: 0.2.0") {
		t.Fatalf("moved to a version it can't plan: %s", raw)
	}
	if err := os.WriteFile(filepath.Join(dir, "stacks", "greeter", "stack.yaml"), []byte(strings.Replace(string(raw), "    GREETING: hi\n", "    GREETING: hi\n    ADMIN: ada\n", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err = e.fleet.LoadStack("greeter"); err != nil {
		t.Fatal(err)
	}
	if moved, blocked, err = r.templateMove(e, s, false); !moved || err != nil || blocked != "" {
		t.Errorf("with the value: moved %v, %v, %q", moved, err, blocked)
	}

	// 1.0.0: announced, not moved.
	bump("1.0.0", "services:\n  web:\n    image: nginx:1.29-alpine\n")
	log.Reset()
	r.once(ctx)
	if strings.Contains(log.String(), "→ 1.0.0") || !strings.Contains(log.String(), "a new major version") {
		t.Errorf("major:\n%s", log.String())
	}
	raw, _ = os.ReadFile(filepath.Join(dir, "stacks", "greeter", "stack.yaml")) //nolint:gosec // the test's fleet
	if !strings.Contains(string(raw), "version: 0.3.0") {
		t.Errorf("moved across a major: %s", raw)
	}
}
