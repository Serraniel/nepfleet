// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Serraniel/nepfleet/internal/api"
	"github.com/Serraniel/nepfleet/internal/deploy"
)

// The loop puts back what Docker lost since the last apply, once it has seen
// it twice, and leaves alone what can be meant.
func TestReconcileDrift(t *testing.T) {
	c, dir, _ := rollbackFleet(t)
	st := filepath.Join(dir, "stacks", "web")
	for name, y := range map[string]string{
		"stack.yaml":   "apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: web}\nspec: {target: local, apply: auto}\n",
		"compose.yaml": "services:\n  web:\n    image: nginx:1.29-alpine\n  side:\n    image: nginx:1.29-alpine\n",
	} {
		if err := os.WriteFile(filepath.Join(st, name), []byte(y), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tgit(t, dir, "commit", "-qam", "auto", "--no-verify")
	var log bytes.Buffer
	ctx := context.Background()
	t.Cleanup(func() { removeTestProject(t, c.stateDir) })
	apply := func() string {
		t.Helper()
		log.Reset()
		if err := runApply(ctx, c, []string{"web"}, applyOptions{yes: true, wait: applyWait}, &log, &log); err != nil {
			t.Fatalf("%v\n%s", err, log.String())
		}
		return log.String()
	}
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput() //nolint:gosec // the test's own containers
		if err != nil {
			t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	id := func(service string) string {
		t.Helper()
		return docker("ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project=web", "--filter", "label=com.docker.compose.service="+service)
	}
	r := newReconciler(c, reconcileEvery, &log)
	round := func() string {
		t.Helper()
		log.Reset()
		if !r.once(ctx) {
			t.Fatal("busy")
		}
		return log.String()
	}
	apply()
	side := id("side")
	// The API says what nepfleet verify does.
	verify := func() *api.StackVerify {
		t.Helper()
		v, err := verifyAPI(ctx, c, "web")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := verify(); !v.Clean || len(v.Findings) != 0 || v.Commit == "" {
		t.Errorf("after an apply: %+v", v)
	}
	docker("stop", "-t", "0", side)
	if v := verify(); v.Clean || len(v.Findings) != 1 || v.Findings[0].Service != "side" || v.Findings[0].Kind != deploy.FindingHealth {
		t.Errorf("a stopped container: %+v", v)
	}
	docker("start", side)
	if _, err := verifyAPI(ctx, c, "nope"); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("an unknown stack: %v", err)
	}
	other := c
	other.host = "elsewhere"
	if v, err := verifyAPI(ctx, other, "web"); err != nil || !v.Clean {
		t.Errorf("target local on any host: %+v, %v", v, err)
	}
	y := filepath.Join(st, "stack.yaml")
	was, _ := os.ReadFile(y) //nolint:gosec // the test's own file
	if err := os.WriteFile(y, bytes.Replace(was, []byte("target: local"), []byte("target: nas"), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	var invalid *api.UnplannableError
	if _, err := verifyAPI(ctx, c, "web"); !errors.As(err, &invalid) || !strings.Contains(invalid.Reason, "nas") {
		t.Errorf("a stack of another host: %v", err)
	}
	if err := os.WriteFile(y, was, 0o600); err != nil {
		t.Fatal(err)
	}

	// A removed container comes back in the second round.
	docker("rm", "-f", id("web"))
	if out := round(); strings.Contains(out, "repairing") {
		t.Errorf("repaired at first sight:\n%s", out)
	}
	if out := round(); !strings.Contains(out, "repaired and healthy") || id("web") == "" {
		t.Fatalf("a removed container isn't back:\n%s", out)
	}
	if id("side") != side {
		t.Error("the repair replaced a service that was fine")
	}
	if out := round(); strings.Contains(out, "repair") {
		t.Errorf("repaired again:\n%s", out)
	}

	// So does a lost network, by nepfleet apply, which said "up to date".
	docker("network", "disconnect", "web_default", id("web"))
	if out := apply(); !strings.Contains(out, "web: not on network web_default") || !strings.Contains(out, "repaired") {
		t.Errorf("a lost network isn't repaired:\n%s", out)
	}

	// A stopped container stays stopped.
	docker("stop", "-t", "1", id("web"))
	round()
	if out := round(); strings.Contains(out, "repair") {
		t.Errorf("started a stopped container:\n%s", out)
	}
	if s := docker("inspect", "-f", "{{.State.Status}}", id("web")); s != "exited" {
		t.Errorf("the stopped container is %s", s)
	}
	docker("start", id("web"))

	// Without NepFleet's record the stack isn't forgotten, nor restarted.
	web := id("web")
	manifest := filepath.Join(deploy.StackDir(c.stateDir, "web"), ".nepfleet", "manifest.json")
	if err := os.Remove(manifest); err != nil {
		t.Fatal(err)
	}
	if out := round(); !strings.Contains(out, "recorded it") {
		t.Errorf("a running stack without a record isn't recorded:\n%s", out)
	}
	if out := round(); strings.Contains(out, "web") || id("web") != web {
		t.Errorf("not settled after recording:\n%s", out)
	}

	// Nor without its whole working directory (D14: derived): the files are
	// written again, and the containers stay.
	work := deploy.StackDir(c.stateDir, "web")
	if err := os.Rename(work, work+".lost"); err != nil {
		t.Fatal(err)
	}
	if out := round(); !strings.Contains(out, "recorded it") || id("web") != web {
		t.Errorf("a running stack without its directory:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(work, "compose.yaml")); err != nil {
		t.Errorf("the files weren't written again: %v", err)
	}
	if out := round(); strings.Contains(out, "web") || id("web") != web {
		t.Errorf("not settled after its directory came back:\n%s", out)
	}

	// One that differs waits for a person.
	if err := os.Remove(manifest); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st, "compose.yaml"), []byte("services:\n  web:\n    image: nginx:1.29-alpine\n    environment: {GREETING: hi}\n  side:\n    image: nginx:1.29-alpine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := round(); !strings.Contains(out, "no record of applying it") || id("web") != web {
		t.Errorf("a running stack without a record that differs:\n%s", out)
	}
}
