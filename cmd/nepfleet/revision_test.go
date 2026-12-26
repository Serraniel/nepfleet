// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Serraniel/nepfleet/internal/lock"
)

// A template whose files change without a new version (Dependabot updates an
// image within its track) reaches an auto stack by itself, once.
func TestReconcileTakesANewerRevision(t *testing.T) {
	c, dir, _ := rollbackFleet(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	src := t.TempDir()
	description := "x"
	revise := func(image, msg string) string {
		t.Helper()
		for name, content := range map[string]string{
			"apps/app/template.yaml": "apiVersion: nepfleet/v1alpha1\nkind: Template\nmetadata: {name: app, title: App, description: " + description + ", tier: app, category: other}\nspec:\n  version: 1.0.0\n  compose: compose.yaml\n  images: [{name: nginx, track: minor}]\n",
			"apps/app/compose.yaml":  "services:\n  web:\n    image: " + image + "\n",
		} {
			p := filepath.Join(src, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		tgit(t, src, "add", "-A")
		tgit(t, src, "-c", "user.name=t", "-c", "user.email=t@example.test", "-c", "commit.gpgsign=false", "commit", "-qm", msg, "--no-verify", "--allow-empty")
		return tgit(t, src, "rev-parse", "HEAD")
	}
	tgit(t, src, "init", "-q", "-b", "main")
	revise("nginx:1.28-alpine", "one")
	setFleet(t, dir, "  templateSources:\n", "  templateSources:\n    - name: local\n      url: file://"+src+"\n      ref: main\n")
	st := filepath.Join(dir, "stacks", "web")
	y := "apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: web}\nspec:\n  target: local\n  apply: auto\n  template: {source: local, name: app, version: 1.0.0}\n"
	if err := os.WriteFile(filepath.Join(st, "stack.yaml"), []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(st, "compose.yaml"))
	tgit(t, dir, "add", "-A")
	tgit(t, dir, "commit", "-qm", "web", "--no-verify")
	c.offline = false
	t.Cleanup(func() { removeTestProject(t, c.stateDir) })
	var log bytes.Buffer
	ctx := context.Background()
	if err := runApply(ctx, c, []string{"web"}, applyOptions{yes: true, wait: applyWait}, &log, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	tgit(t, dir, "add", "-A")
	tgit(t, dir, "commit", "-qm", "lock", "--no-verify")
	image := func() string {
		out, _ := exec.Command("docker", "ps", "--format", "{{.Image}}", "--filter", "label=com.docker.compose.project=web").Output()
		return strings.TrimSpace(string(out))
	}
	pin := func() string {
		l, err := lock.Load(st)
		if err != nil || l.Template == nil {
			t.Fatalf("lock: %v", err)
		}
		return l.Template.Commit
	}
	r := newReconciler(c, reconcileEvery, &log)

	// Another commit in the source, the template unchanged: nothing moves.
	before := pin()
	revise("nginx:1.28-alpine", "unrelated")
	log.Reset()
	r.once(ctx)
	if strings.Contains(log.String(), "newer revision") || strings.Contains(log.String(), "applying web") || pin() != before {
		t.Fatalf("moved without a change:\n%s", log.String())
	}

	// Its image is updated, the version stays: the stack takes it.
	head := revise("nginx:1.29-alpine", "image")
	log.Reset()
	r.once(ctx)
	if !strings.Contains(log.String(), "template app 1.0.0, newer revision") || !strings.Contains(log.String(), "applied and healthy") {
		t.Fatalf("not taken:\n%s", log.String())
	}
	if got := pin(); got != head {
		t.Errorf("pin %s, want %s", got, head)
	}
	if got := image(); got != "nginx:1.29-alpine" {
		t.Errorf("runs %q", got)
	}
	if out := tgit(t, dir, "status", "--porcelain"); out != "" {
		t.Errorf("left uncommitted:\n%s", out)
	}

	// Once: the next round has nothing to do.
	log.Reset()
	r.once(ctx)
	if strings.Contains(log.String(), "newer revision") || strings.Contains(log.String(), "applying web") {
		t.Errorf("taken again:\n%s", log.String())
	}

	// Only its metadata changes: nothing to apply, but the pin moves, once,
	// so later rounds don't plan it again.
	description = "y"
	head = revise("nginx:1.29-alpine", "metadata")
	log.Reset()
	r.once(ctx)
	if strings.Contains(log.String(), "applying web") || !strings.Contains(log.String(), "nothing it runs changed") {
		t.Errorf("metadata:\n%s", log.String())
	}
	if got := pin(); got != head {
		t.Errorf("pin %s, want %s", got, head)
	}
	if out := tgit(t, dir, "status", "--porcelain"); out != "" {
		t.Errorf("left uncommitted:\n%s", out)
	}
	log.Reset()
	r.once(ctx)
	if strings.Contains(log.String(), "newer revision") {
		t.Errorf("metadata taken again:\n%s", log.String())
	}

	// A rollback to the old image stays: reconcile doesn't take the newer
	// revision again until a person changes the stack.
	e, err := c.open()
	if err != nil {
		t.Fatal(err)
	}
	old := tgit(t, dir, "log", "--format=%H", "-n1", "--grep=^lock$")
	log.Reset()
	if err := e.rollback(c, "web", old, rollbackOptions{yes: true, confirm: true}, &log, &log); err != nil {
		t.Fatalf("rollback: %v\n%s", err, log.String())
	}
	if got := image(); got != "nginx:1.28-alpine" {
		t.Fatalf("rolled back to %q", got)
	}
	tgit(t, dir, "add", "-A")
	tgit(t, dir, "commit", "-qm", "chore(web): record the apply", "--no-verify", "--allow-empty")
	for range 2 {
		log.Reset()
		r.once(ctx)
		if strings.Contains(log.String(), "newer revision") || image() != "nginx:1.28-alpine" {
			t.Fatalf("the rollback was undone:\n%s", log.String())
		}
	}
	// Its image updates (a rebuilt tag) keep the template pin too.
	before = pin()
	log.Reset()
	if err := runApply(ctx, c, []string{"web"}, applyOptions{yes: true, wait: applyWait, updateLock: true, keepPin: rolledBack(e, mustStack(t, e, "web"))}, &log, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if got := pin(); got != before || image() != "nginx:1.28-alpine" {
		t.Fatalf("an image update undid the rollback (pin %s):\n%s", got, log.String())
	}
	tgit(t, dir, "add", "-A")
	tgit(t, dir, "commit", "-qm", "chore(web): record the apply", "--no-verify", "--allow-empty")

	// A person changes the stack: it takes updates again.
	raw, err := os.ReadFile(filepath.Join(st, "stack.yaml")) //nolint:gosec // the test's fleet
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st, "stack.yaml"), append(raw, []byte("# checked\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	tgit(t, dir, "commit", "-qam", "web: checked", "--no-verify")
	log.Reset()
	r.once(ctx)
	if !strings.Contains(log.String(), "newer revision") || image() != "nginx:1.29-alpine" {
		t.Fatalf("not taken after a change:\n%s", log.String())
	}

	// The same for a new version: rolled back, it stays, and says why.
	version := func(v string) {
		t.Helper()
		f := filepath.Join(src, "apps", "app", "template.yaml")
		raw, err := os.ReadFile(f) //nolint:gosec // the test's template
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(strings.Replace(string(raw), "version: 1.0.0", "version: "+v, 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		tgit(t, src, "-c", "user.name=t", "-c", "user.email=t@example.test", "-c", "commit.gpgsign=false", "commit", "-qam", v, "--no-verify")
	}
	version("1.1.0")
	log.Reset()
	r.once(ctx)
	if !strings.Contains(log.String(), "template app 1.0.0 → 1.1.0") {
		t.Fatalf("not moved:\n%s", log.String())
	}
	tgit(t, dir, "add", "-A")
	tgit(t, dir, "commit", "-qm", "chore(web): record the apply", "--no-verify", "--allow-empty")
	log.Reset()
	if err := e.rollback(c, "web", "", rollbackOptions{yes: true, confirm: true}, &log, &log); err != nil {
		t.Fatalf("rollback: %v\n%s", err, log.String())
	}
	tgit(t, dir, "add", "-A")
	tgit(t, dir, "commit", "-qm", "chore(web): record the apply", "--no-verify", "--allow-empty")
	log.Reset()
	r.once(ctx)
	if strings.Contains(log.String(), "→ 1.1.0") || !strings.Contains(log.String(), "was rolled back") {
		t.Errorf("version after a rollback:\n%s", log.String())
	}
	if raw, _ := os.ReadFile(filepath.Join(st, "stack.yaml")); !strings.Contains(string(raw), "version: 1.0.0") { //nolint:gosec // the test's fleet
		t.Errorf("stack.yaml: %s", raw)
	}

	if !rolledBack(e, mustStack(t, e, "web")) {
		t.Error("not seen as rolled back")
	}
}
