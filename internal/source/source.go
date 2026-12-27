// SPDX-License-Identifier: AGPL-3.0-or-later

// Package source resolves template sources from fleet.yaml to directories:
// local paths as they are, git repositories cloned into a cache and checked
// out at their ref.
package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Serraniel/nepfleet/internal/fleet"
	"github.com/Serraniel/nepfleet/internal/template"
)

// ErrVersion means the template's version differs from the stack's pin.
var ErrVersion = errors.New("version mismatch")

// Resolver turns sources into directories.
type Resolver struct {
	Fleet *fleet.Fleet
	// Cache holds clones; defaults to $XDG_CACHE_HOME/nepfleet/sources.
	Cache string
	// Offline skips fetching and uses the cached clone as is.
	Offline bool
	// Warn, if set, gets a line when a fetch failed and the cached clone is
	// used instead (no network, the remote down).
	Warn io.Writer

	resolved map[string]Resolved
}

// Resolved is a source at a concrete revision.
type Resolved struct {
	Dir    string
	Commit string // empty for local paths outside git
	// Pinnable: a git URL source, whose commits can be checked out again.
	// Local paths are used as they are.
	Pinnable bool
}

// Resolve returns the source's directory, fetching it once per Resolver.
func (r *Resolver) Resolve(name string) (Resolved, error) {
	if res, ok := r.resolved[name]; ok {
		return res, nil
	}
	src, ok := r.Fleet.Source(name)
	if !ok {
		return Resolved{}, fmt.Errorf("unknown template source %q (see fleet.yaml spec.templateSources)", name)
	}
	var res Resolved
	var err error
	if src.Path != "" {
		dir := src.Path
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(r.Fleet.Dir, dir)
		}
		res = Resolved{Dir: dir}
		res.Commit, _ = git(dir, "rev-parse", "HEAD")
	} else {
		res, err = r.clone(src)
		res.Pinnable = true
	}
	if err != nil {
		return Resolved{}, err
	}
	if r.resolved == nil {
		r.resolved = map[string]Resolved{}
	}
	r.resolved[name] = res
	return res, nil
}

// Template loads a template by name from a source. Templates live in
// <source>/system/<name> or <source>/apps/<name>.
func (r *Resolver) Template(ref fleet.TemplateRef) (*template.Template, Resolved, error) {
	res, err := r.Resolve(ref.Source)
	if err != nil {
		return nil, res, err
	}
	return r.load(ref, res)
}

// Revised is the source's current commit when the template's files there
// differ from those at commit (a lock pin): a newer revision, of the same
// version or not, such as an image updated within its track. "" when they
// are the same, the source isn't pinnable, or commit is no longer in it.
func (r *Resolver) Revised(ref fleet.TemplateRef, commit string) (string, error) {
	res, err := r.Resolve(ref.Source)
	if err != nil || !res.Pinnable || commit == "" || commit == res.Commit {
		return "", err
	}
	for _, tier := range []string{"system", "apps"} {
		path := tier + "/" + ref.Name
		now, err := git(res.Dir, "rev-parse", "--verify", "--quiet", res.Commit+":"+path)
		if err != nil {
			continue
		}
		then, err := git(res.Dir, "rev-parse", "--verify", "--quiet", commit+":"+path)
		if err != nil || then == now {
			// Not in the old commit (moved between tiers, or a rewritten
			// history): that is a plan's business, not an update's.
			return "", nil
		}
		return res.Commit, nil
	}
	return "", nil
}

// TemplateAt loads a template from a source at a given commit (a lock pin):
// the commit is checked out once into its own directory next to the clone.
func (r *Resolver) TemplateAt(ref fleet.TemplateRef, commit string) (*template.Template, Resolved, error) {
	res, err := r.Resolve(ref.Source)
	if err != nil {
		return nil, res, err
	}
	if commit == res.Commit || !res.Pinnable {
		return r.load(ref, res)
	}
	dir := filepath.Join(filepath.Dir(res.Dir), "pinned", ref.Source+"@"+commit)
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if _, err := git(res.Dir, "cat-file", "-e", commit+"^{commit}"); err != nil {
			return nil, res, fmt.Errorf("source %s has no commit %s (rewritten history?); apply --update-lock moves the pin", ref.Source, commit)
		}
		_ = os.RemoveAll(dir)
		if err := os.MkdirAll(filepath.Dir(dir), 0o750); err != nil {
			return nil, res, err
		}
		if _, err := git(res.Dir, "worktree", "add", "--quiet", "--detach", dir, commit); err != nil {
			return nil, res, err
		}
	}
	return r.load(ref, Resolved{Dir: dir, Commit: commit, Pinnable: true})
}

func (r *Resolver) load(ref fleet.TemplateRef, res Resolved) (*template.Template, Resolved, error) {
	for _, tier := range []string{"system", "apps"} {
		dir := filepath.Join(res.Dir, tier, ref.Name)
		if _, err := os.Stat(filepath.Join(dir, "template.yaml")); err != nil {
			continue
		}
		t, err := template.Load(dir)
		if err != nil {
			return nil, res, err
		}
		if err := t.Validate(); err != nil {
			return nil, res, fmt.Errorf("template %s/%s is invalid: %w", ref.Source, ref.Name, err)
		}
		if ref.Version != "" && t.Spec.Version != ref.Version {
			return nil, res, fmt.Errorf("template %s/%s is version %s, stack pins %s (upgrade with a migration, or change the pin): %w",
				ref.Source, ref.Name, t.Spec.Version, ref.Version, ErrVersion)
		}
		return t, res, nil
	}
	return nil, res, fmt.Errorf("template %q not found in source %q", ref.Name, ref.Source)
}

func (r *Resolver) clone(src fleet.Source) (Resolved, error) {
	cache := r.Cache
	if cache == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return Resolved{}, err
		}
		cache = filepath.Join(base, "nepfleet", "sources")
	}
	dir := filepath.Join(cache, src.Name)
	ref := src.Ref
	if ref == "" {
		ref = "main"
	}
	var fetchErr error
	if _, err := os.Stat(filepath.Join(dir, ".git")); errors.Is(err, os.ErrNotExist) {
		if r.Offline {
			return Resolved{}, fmt.Errorf("source %s is not cached and --offline is set", src.Name)
		}
		if err := os.MkdirAll(cache, 0o750); err != nil {
			return Resolved{}, err
		}
		if _, err := git(cache, "clone", "--quiet", "--", src.URL, src.Name); err != nil {
			return Resolved{}, err
		}
	} else if url, _ := git(dir, "remote", "get-url", "origin"); url != src.URL {
		return Resolved{}, fmt.Errorf("cached source %s points at %s, fleet.yaml says %s; remove %s", src.Name, url, src.URL, dir)
	} else if !r.Offline {
		// The clone has every commit fetched before, so the lock pins
		// still load: carry on with it rather than fail each stack.
		// Resolve then keeps it, so the fetch isn't tried for each.
		_, fetchErr = git(dir, "fetch", "--quiet", "--tags", "--force", "origin")
	}
	// A branch follows origin; a tag or commit is used as is.
	target := ref
	if _, err := git(dir, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+ref); err == nil {
		target = "origin/" + ref
	}
	if _, err := git(dir, "checkout", "--quiet", "--detach", target); err != nil {
		return Resolved{}, fmt.Errorf("source %s: ref %q: %w", src.Name, ref, err)
	}
	commit, err := git(dir, "rev-parse", "HEAD")
	if err != nil {
		return Resolved{}, err
	}
	if fetchErr != nil && r.Warn != nil {
		fmt.Fprintf(r.Warn, "nepfleet: couldn't fetch template source %s, so newer templates there aren't seen; using the cached copy at %.12s: %v\n", src.Name, commit, fetchErr)
	}
	return Resolved{Dir: dir, Commit: commit}, nil
}

// gitTimeout bounds each git command: a clone or fetch that hangs (a slow
// or silent remote) would otherwise hold up an edit or apply, and with it
// every change over the API.
var gitTimeout = 2 * time.Minute

func git(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	// SIGTERM, not a kill: git then removes its lock files.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("git %s didn't finish within %s and was stopped", args[0], gitTimeout)
	}
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}
