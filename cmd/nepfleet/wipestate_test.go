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
)

// Everything NepFleet writes down about a stack can be made again from the
// fleet repository and Docker: after deleting it and a restart, the loop
// records what runs, touches nothing, and verify is clean.
func TestWipedStateComesBack(t *testing.T) {
	c, dir, _ := rollbackFleet(t)
	const project = "wipe-it"
	st := filepath.Join(dir, "stacks", project)
	if err := os.Rename(filepath.Join(dir, "stacks", "web"), st); err != nil {
		t.Fatal(err)
	}
	for name, y := range map[string]string{
		"stack.yaml":   "apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: " + project + "}\nspec: {target: local, apply: auto}\n",
		"compose.yaml": "services:\n  web:\n    image: nginx:1.29-alpine\n    environment: {GREETING: hi}\n",
	} {
		if err := os.WriteFile(filepath.Join(st, name), []byte(y), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tgit(t, dir, "add", "-A")
	tgit(t, dir, "commit", "-qm", "auto", "--no-verify")
	t.Cleanup(func() { removeTestProject(t, c.stateDir) })
	var log bytes.Buffer
	ctx := context.Background()
	if err := runApply(ctx, c, []string{project}, applyOptions{yes: true, wait: applyWait}, &log, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	tgit(t, dir, "add", "-A")
	tgit(t, dir, "commit", "-qm", "lock", "--no-verify")
	running := func() string {
		out, err := exec.Command("docker", "ps", "--no-trunc", "--format", "{{.ID}} {{.CreatedAt}}", "--filter", "label=com.docker.compose.project="+project).Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	verify := func(when string) {
		t.Helper()
		e, err := c.open()
		if err != nil {
			t.Fatal(err)
		}
		rep, err := e.verify(ctx, deploy.Docker{}, []string{project}, deploy.VerifyOptions{MaxRestarts: 5})
		if err != nil {
			t.Fatal(err)
		}
		if !rep.Clean {
			t.Errorf("%s: %+v", when, rep)
		}
	}
	verify("after the apply")
	before := running()

	if err := os.RemoveAll(c.stateDir); err != nil {
		t.Fatal(err)
	}
	// A new reconciler is a restarted server: nothing is left in memory.
	r := newReconciler(c, reconcileEvery, &log)
	for _, round := range []string{"first round", "second round"} {
		log.Reset()
		if !r.once(ctx) {
			t.Fatal("busy")
		}
		if got := running(); before == "" || got != before {
			t.Fatalf("%s changed what runs: %q, was %q\n%s", round, got, before, log.String())
		}
		verify(round)
		if strings.Contains(log.String(), "recorded it") != (round == "first round") {
			t.Errorf("%s:\n%s", round, log.String())
		}
	}
	if m, err := deploy.Applied(deploy.StackDir(c.stateDir, project)); err != nil || m == nil || len(m.Images) == 0 {
		t.Errorf("the record isn't back: %+v, %v", m, err)
	}
	if out := tgit(t, dir, "status", "--porcelain"); out != "" {
		t.Errorf("Docker's state was written into the repository:\n%s", out)
	}
}
