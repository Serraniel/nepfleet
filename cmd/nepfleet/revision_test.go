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
}
