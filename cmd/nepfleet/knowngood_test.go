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
	"time"

	"github.com/Serraniel/nepfleet/internal/deploy"
)

// A version that ran a day is marked, a broken one after it isn't, and
// rollback --last-good brings the marked one back.
func TestRollbackLastGood(t *testing.T) {
	c, dir, _ := rollbackFleet(t)
	const project = "good-it"
	if err := os.Rename(filepath.Join(dir, "stacks", "web"), filepath.Join(dir, "stacks", project)); err != nil {
		t.Fatal(err)
	}
	commit := func(compose string) {
		t.Helper()
		for name, y := range map[string]string{
			"stack.yaml":   "apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: " + project + "}\nspec: {target: local, apply: auto}\n",
			"compose.yaml": compose,
		} {
			if err := os.WriteFile(filepath.Join(dir, "stacks", project, name), []byte(y), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		tgit(t, dir, "add", "-A")
		tgit(t, dir, "commit", "-qm", "change", "--no-verify")
	}
	t.Cleanup(func() { removeTestProject(t, c.stateDir) })
	var log bytes.Buffer
	ctx := context.Background()
	apply := func() error {
		log.Reset()
		err := runApply(ctx, c, []string{project}, applyOptions{yes: true, wait: 30 * time.Second}, &log, &log)
		commitAPIApply(c, project, reconcileAuthor, &log)
		return err
	}
	tags := func() string { return tgit(t, dir, "tag", "--list", "good/*") }
	container := func() string {
		out, _ := exec.Command("docker", "ps", "-aq", "--filter", "label=com.docker.compose.project="+project).Output()
		return strings.TrimSpace(string(out))
	}
	rollback := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := cmdRollback(append([]string{"--fleet", c.fleetDir, "--state", c.stateDir, "--host", c.host, "--yes"}, args...), &out, &out)
		return out.String(), err
	}
	verify := func() *verifyReport {
		t.Helper()
		e, err := c.open()
		if err != nil {
			t.Fatal(err)
		}
		rep, err := e.verify(ctx, deploy.Docker{}, []string{project}, deploy.VerifyOptions{MaxRestarts: 5})
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}

	const works = "services:\n  web:\n    image: nginx:1.29-alpine\n    environment: {VERSION: works}\n"
	commit(works)
	if err := apply(); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if out, err := rollback("--last-good", project); err == nil || !strings.Contains(err.Error(), "known to be good yet") {
		t.Errorf("went back without a known-good version: %v\n%s", err, out)
	}
	r := newReconciler(c, reconcileEvery, &log)
	r.goodAfter = knownGoodAfter
	now := time.Now()
	r.markGood(ctx, now)
	if got := tags(); got != "" {
		t.Fatalf("marked at once: %s", got)
	}

	// A difference that lasts starts the wait again; one round doesn't.
	stop := func(cmd string) {
		t.Helper()
		if out, err := exec.Command("docker", cmd, container()).CombinedOutput(); err != nil { //nolint:gosec // the test's own container
			t.Fatalf("%v: %s", err, out)
		}
	}
	stop("kill")
	r.markGood(ctx, now.Add(20*time.Hour))
	r.markGood(ctx, now.Add(21*time.Hour))
	stop("start")
	r.markGood(ctx, now.Add(25*time.Hour))
	if got := tags(); got != "" {
		t.Fatalf("marked 4 hours after a difference: %s", got)
	}
	stop("kill")
	r.markGood(ctx, now.Add(40*time.Hour))
	stop("start")
	r.markGood(ctx, now.Add(46*time.Hour))
	if got := tags(); strings.Count(got, "good/"+project+"/") != 1 {
		t.Fatalf("tags after a stable day: %q\n%s", got, log.String())
	}
	good := tags()
	r.markGood(ctx, now.Add(80*time.Hour))
	if got := tags(); got != good {
		t.Errorf("marked twice: %s", got)
	}
	if out, err := rollback("--last-good", project); err != nil || !strings.Contains(out, "already at its last known-good") {
		t.Errorf("nothing to go back to: %v\n%s", err, out)
	}

	for name, broken := range map[string]string{
		"failing health check":     "services:\n  web:\n    image: nginx:1.29-alpine\n    environment: {VERSION: broken}\n    healthcheck: {test: [CMD, 'false'], interval: 1s, retries: 1}\n",
		"image that doesn't exist": "services:\n  web:\n    image: nginx:0.0.0-no-such-tag\n",
	} {
		commit(broken)
		if err := apply(); err == nil {
			t.Fatalf("%s: applied\n%s", name, log.String())
		}
		r.markGood(ctx, time.Now().Add(1000*time.Hour))
		if got := tags(); got != good {
			t.Fatalf("%s: a broken version is marked: %s", name, got)
		}
		if verify().Clean {
			t.Fatalf("%s: verify is clean though the repository says something else", name)
		}
		args := []string{"--last-good", "--all"}
		if strings.HasPrefix(name, "image") {
			args = []string{"--last-good", project}
		}
		if out, err := rollback(args...); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		if rep := verify(); !rep.Clean {
			t.Errorf("%s: after the rollback: %+v", name, rep.Stacks)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "stacks", project, "compose.yaml"))
		if err != nil || string(raw) != works {
			t.Errorf("%s: not the known-good files: %s", name, raw)
		}
	}
	e, err := c.open()
	if err != nil {
		t.Fatal(err)
	}
	h, err := e.historyAt(project, "stacks/"+project, 20)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, x := range h {
		if x.KnownGood {
			n++
		}
	}
	if n != 1 {
		t.Errorf("history has %d known-good versions: %+v", n, h)
	}
}
