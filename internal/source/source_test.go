// SPDX-License-Identifier: AGPL-3.0-or-later

package source

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Serraniel/nepfleet/internal/fleet"
	"github.com/Serraniel/nepfleet/internal/template"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "user.name=t", "-c", "user.email=t@example.org", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// writeDemo puts the template test fixture at apps/demo with a version.
func writeDemo(t *testing.T, repo, version string) {
	t.Helper()
	dir := filepath.Join(repo, "apps", "demo")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"template.yaml", "compose.yaml"} {
		raw, err := os.ReadFile(filepath.Join("..", "template", "testdata", "demo", f))
		if err != nil {
			t.Fatal(err)
		}
		if f == "template.yaml" {
			lines := strings.Split(string(raw), "\n")
			for i, l := range lines {
				if strings.HasPrefix(l, "  version: ") {
					lines[i] = "  version: " + version
				}
			}
			raw = []byte(strings.Join(lines, "\n"))
		}
		if err := os.WriteFile(filepath.Join(dir, f), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTemplateAtPinnedCommit(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "catalogue")
	if err := os.MkdirAll(repo, 0o750); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "init", "-q")
	writeDemo(t, repo, "1.0.0")
	run(t, repo, "add", "-A")
	run(t, repo, "commit", "-qm", "one")
	first := run(t, repo, "rev-parse", "HEAD")
	writeDemo(t, repo, "1.1.0")
	run(t, repo, "commit", "-qam", "two")

	f := &fleet.Fleet{Dir: root}
	f.Spec.TemplateSources = []fleet.Source{{Name: "official", URL: repo}}
	r := &Resolver{Fleet: f, Cache: filepath.Join(root, "cache")}
	ref := fleet.TemplateRef{Source: "official", Name: "demo"}

	tpl, res, err := r.Template(ref)
	if err != nil {
		t.Fatal(err)
	}
	if tpl.Spec.Version != "1.1.0" || !res.Pinnable || res.Commit == first {
		t.Fatalf("current: version %s, %+v", tpl.Spec.Version, res)
	}
	tpl, res, err = r.TemplateAt(ref, first)
	if err != nil {
		t.Fatal(err)
	}
	if tpl.Spec.Version != "1.0.0" || res.Commit != first {
		t.Fatalf("pinned: version %s, %+v", tpl.Spec.Version, res)
	}
	// The pinned checkout is reused, and the clone itself stays current.
	if _, _, err := r.TemplateAt(ref, first); err != nil {
		t.Fatal(err)
	}
	if tpl, _, _ := r.Template(ref); tpl.Spec.Version != "1.1.0" {
		t.Errorf("the clone moved to the pin: %s", tpl.Spec.Version)
	}
	if _, _, err := r.TemplateAt(ref, strings.Repeat("ab", 20)); err == nil || !strings.Contains(err.Error(), "--update-lock") {
		t.Errorf("unknown commit: %v", err)
	}

	// The source moves to a version this NepFleet can't run: that is what
	// loading it says, also for a stack that pins the version it has, and
	// the pinned commit still loads.
	tplFile := filepath.Join(repo, "apps", "demo", "template.yaml")
	raw, err := os.ReadFile(tplFile)
	if err != nil {
		t.Fatal(err)
	}
	raw = []byte(strings.Replace(string(raw), "  version: 1.1.0\n", "  version: 1.2.0\n  requires: {nepfleet: \">=99.0.0\"}\n", 1))
	if err := os.WriteFile(tplFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "commit", "-qam", "three")
	r = &Resolver{Fleet: f, Cache: filepath.Join(root, "cache")}
	var nn *template.NeedsNewerError
	for _, v := range []string{"", "1.1.0"} {
		ref.Version = v
		if _, _, err := r.Template(ref); !errors.As(err, &nn) || nn.Needs != "99.0.0" || nn.Version != "1.2.0" {
			t.Errorf("pin %q: %v", v, err)
		}
	}
	ref.Version = "1.0.0"
	if tpl, _, err := r.TemplateAt(ref, first); err != nil || tpl.Spec.Version != "1.0.0" {
		t.Errorf("pinned commit: %v", err)
	}
}

func TestRevised(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "catalogue")
	if err := os.MkdirAll(filepath.Join(repo, "apps", "other"), 0o750); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "init", "-q")
	writeDemo(t, repo, "1.0.0")
	run(t, repo, "add", "-A")
	run(t, repo, "commit", "-qm", "one")
	first := run(t, repo, "rev-parse", "HEAD")
	// Another template changes: not a revision of demo.
	if err := os.WriteFile(filepath.Join(repo, "apps", "other", "README.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "add", "-A")
	run(t, repo, "commit", "-qm", "other")

	f := &fleet.Fleet{Dir: root}
	f.Spec.TemplateSources = []fleet.Source{{Name: "official", URL: repo}}
	ref := fleet.TemplateRef{Source: "official", Name: "demo", Version: "1.0.0"}
	revised := func() string {
		t.Helper()
		got, err := (&Resolver{Fleet: f, Cache: filepath.Join(root, "cache")}).Revised(ref, first)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := revised(); got != "" {
		t.Errorf("unchanged template: %s", got)
	}
	// Dependabot updates its image, and the version stays.
	compose := filepath.Join(repo, "apps", "demo", "compose.yaml")
	raw, err := os.ReadFile(compose)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(compose, []byte(strings.Replace(string(raw), "nginx:1.29-alpine", "nginx:1.30-alpine", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "commit", "-qam", "image")
	head := run(t, repo, "rev-parse", "HEAD")
	if got := revised(); got != head {
		t.Errorf("revised image: %q, want %s", got, head)
	}
	// A commit the source doesn't have, and a template it doesn't have.
	if got, err := (&Resolver{Fleet: f, Cache: filepath.Join(root, "cache")}).Revised(ref, strings.Repeat("ab", 20)); got != "" || err != nil {
		t.Errorf("unknown commit: %q %v", got, err)
	}
	ref.Name = "missing"
	if got := revised(); got != "" {
		t.Errorf("missing template: %s", got)
	}
}

// No network: a source cached before still loads, at its pins too, with one
// warning per run, not one failed fetch per stack.
func TestFetchFailsUsesCache(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "catalogue")
	if err := os.MkdirAll(repo, 0o750); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "init", "-q")
	writeDemo(t, repo, "1.0.0")
	run(t, repo, "add", "-A")
	run(t, repo, "commit", "-qm", "one")
	pin := run(t, repo, "rev-parse", "HEAD")
	f := &fleet.Fleet{Dir: root}
	f.Spec.TemplateSources = []fleet.Source{{Name: "official", URL: repo}}
	ref := fleet.TemplateRef{Source: "official", Name: "demo"}
	cache := filepath.Join(root, "cache")
	if _, _, err := (&Resolver{Fleet: f, Cache: cache}).Template(ref); err != nil {
		t.Fatal(err)
	}

	// The remote goes away.
	if err := os.Rename(repo, repo+".gone"); err != nil {
		t.Fatal(err)
	}
	var warn strings.Builder
	r := &Resolver{Fleet: f, Cache: cache, Warn: &warn}
	for range 2 { // two stacks of the same source
		if tpl, _, err := r.Template(ref); err != nil || tpl.Spec.Version != "1.0.0" {
			t.Fatalf("from the cache: %v", err)
		}
	}
	if _, _, err := r.TemplateAt(ref, pin); err != nil {
		t.Errorf("pinned, from the cache: %v", err)
	}
	if n := strings.Count(warn.String(), "couldn't fetch template source official"); n != 1 {
		t.Errorf("%d warnings: %s", n, warn.String())
	}

	// Never cached: that still fails.
	f.Spec.TemplateSources = []fleet.Source{{Name: "official", URL: repo}}
	if _, _, err := (&Resolver{Fleet: f, Cache: filepath.Join(root, "empty")}).Template(ref); err == nil {
		t.Error("a source never cached loaded without its remote")
	}
}
