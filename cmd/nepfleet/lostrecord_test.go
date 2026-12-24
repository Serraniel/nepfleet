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

	"github.com/Serraniel/nepfleet/internal/deploy"
	"github.com/Serraniel/nepfleet/internal/lock"
)

func TestRuns(t *testing.T) {
	l := &lock.Lock{Images: map[string]string{"a:1": "sha256:a", "b:1": "sha256:b"}}
	for _, c := range []struct {
		name    string
		running [][]string
		want    bool
	}{
		{"all pinned", [][]string{{"sha256:a"}, {"sha256:x", "sha256:b"}}, true},
		{"one updated since", [][]string{{"sha256:a"}, {"sha256:x"}}, false},
		{"one built locally", [][]string{{"sha256:a"}, {}}, true},
		{"only built locally", [][]string{{}}, false},
	} {
		if got := runs(l, c.running); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// A lost record must not make a stack with a waiting migration look new.
func TestLostRecordKeepsTheMigration(t *testing.T) {
	c, dir, _ := rollbackFleet(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	src := t.TempDir()
	version := func(v, image, migrations string) {
		t.Helper()
		for name, content := range map[string]string{
			"apps/app/template.yaml": "apiVersion: nepfleet/v1alpha1\nkind: Template\nmetadata: {name: app, title: App, description: x, tier: app, category: other}\nspec:\n  version: " + v + "\n  compose: compose.yaml\n  images: [{name: nginx, track: patch}]\n" + migrations,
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
		tgit(t, src, "-c", "user.name=t", "-c", "user.email=t@example.test", "-c", "commit.gpgsign=false", "commit", "-qm", v, "--no-verify")
	}
	tgit(t, src, "init", "-q", "-b", "main")
	version("1.0.0", "nginx:1.28-alpine", "")
	setFleet(t, dir, "  templateSources:\n", "  templateSources:\n    - name: local\n      url: file://"+src+"\n      ref: main\n")
	stack := func(v string) {
		t.Helper()
		st := filepath.Join(dir, "stacks", "web")
		y := "apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: web}\nspec:\n  target: local\n  apply: auto\n  template: {source: local, name: app, version: " + v + "}\n"
		if err := os.WriteFile(filepath.Join(st, "stack.yaml"), []byte(y), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(filepath.Join(st, "compose.yaml"))
		tgit(t, dir, "add", "-A")
		tgit(t, dir, "commit", "-qm", v, "--no-verify")
	}
	stack("1.0.0")
	c.offline = false
	t.Cleanup(func() { removeTestProject(t, c.stateDir) })
	var log bytes.Buffer
	ctx := context.Background()
	if err := runApply(ctx, c, []string{"web"}, applyOptions{yes: true, wait: applyWait}, &log, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	tgit(t, dir, "add", "-A")
	tgit(t, dir, "commit", "-qm", "lock", "--no-verify")
	id := func() string {
		out, _ := exec.Command("docker", "ps", "-q", "--filter", "label=com.docker.compose.project=web").Output()
		return strings.TrimSpace(string(out))
	}
	before := id()

	version("2.0.0", "nginx:1.29-alpine", "  migrations:\n    - from: '>=1.0.0 <2.0.0'\n      to: 2.0.0\n      description: x\n      backup: recommended\n      rollback: restore\n      steps: [{deploy: true}]\n")
	stack("2.0.0")
	if err := os.RemoveAll(deploy.StackDir(c.stateDir, "web")); err != nil {
		t.Fatal(err)
	}
	log.Reset()
	err := runApply(ctx, c, []string{"web"}, applyOptions{yes: true, wait: applyWait}, &log, &log)
	if err == nil || !strings.Contains(err.Error(), "still runs template version 1.0.0") {
		t.Fatalf("applied over an old version: %v\n%s", err, log.String())
	}
	if before == "" || id() != before {
		t.Error("the stack was touched")
	}
	if err := cmdAdopt([]string{"--fleet", c.fleetDir, "--state", c.stateDir, "--host", c.host, "web"}, &log, &log); err == nil {
		t.Error("adopted at a version that doesn't run")
	}

	// What the message says to do.
	stack("1.0.0")
	if err := cmdAdopt([]string{"--fleet", c.fleetDir, "--state", c.stateDir, "--host", c.host, "web"}, &log, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	stack("2.0.0")
	e, err := c.open()
	if err != nil {
		t.Fatal(err)
	}
	s, err := e.fleet.LoadStack("web")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.prepare(s)
	if err != nil {
		t.Fatal(err)
	}
	if p.plan.Migration == nil || p.plan.Migration.From != "1.0.0" {
		t.Errorf("no migration after adopting: %+v", p.plan)
	}
}
