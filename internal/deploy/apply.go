// SPDX-License-Identifier: AGPL-3.0-or-later

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Serraniel/neptide/pkg/registry"

	"github.com/Serraniel/nepfleet/internal/atomicfile"
	"github.com/Serraniel/nepfleet/internal/lock"
	"github.com/Serraniel/nepfleet/internal/render"
)

// ErrRolledBack means the new version failed and the previous one was
// re-applied. The error wraps the cause.
var ErrRolledBack = errors.New("rolled back to the previous version")

// Runner executes docker commands. Docker is the real implementation.
type Runner interface {
	Run(ctx context.Context, dir string, args ...string) ([]byte, error)
}

// Docker runs the docker CLI.
type Docker struct{}

// Run executes docker with args in dir.
func (Docker) Run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("docker %s: %w: %s", strings.Join(args[:min(3, len(args))], " "), err, tail(stderr.String(), 4))
	}
	return out, nil
}

// Options tune Apply.
type Options struct {
	// WaitTimeout bounds the health gate.
	WaitTimeout time.Duration
	// Commit and Dirty describe the fleet revision being applied.
	Commit string
	Dirty  bool
	// IngressNetwork is created if missing.
	IngressNetwork string
	// HostIPv6 says whether the host has public IPv6, so a new ingress
	// network gets IPv6 too. Asked only when the network is created; nil:
	// try IPv6.
	HostIPv6 func(context.Context) bool
	// APINetwork is created if missing, internal: the stack uses NepFleet's
	// API there, which the server joins when it starts.
	APINetwork string
	// Progress hears each phase as it starts: step of steps, and what it
	// does. The count is known up front, so a bar never goes back.
	Progress func(step, steps int, text string)
	// Lock pins images to digests; nil disables pinning. Sync adds missing
	// images (resolved with Resolver) and drops unused ones; UpdateLock
	// re-resolves every image.
	Lock       *lock.Lock
	Resolver   lock.Resolver
	UpdateLock bool
	// DataSafety, when set, snapshots the running stack's volumes before
	// the new version starts and restores them on rollback (compose only).
	DataSafety *DataSafety
	// Template and TemplateVersion go into the manifest.
	Template        string
	TemplateVersion string
	// Migration runs around the new version's start; a failure rolls back.
	Migration *Migration
}

// Result reports side effects the caller has to persist.
type Result struct {
	// LockChanged means Options.Lock differs and should be saved and committed.
	LockChanged bool
	// Unpinned lists images that could not be resolved and run by tag.
	Unpinned []string
}

// Apply writes the rendered files and brings the stack up. If the stack
// does not become healthy, the previous files are restored and re-applied.
func Apply(ctx context.Context, r Runner, p *Plan, out *render.Output, o Options) (Result, error) {
	var res Result
	if o.WaitTimeout <= 0 {
		o.WaitTimeout = 3 * time.Minute
	}
	prog := newProgress(o, p, hasManifest(p.Dir))
	if o.IngressNetwork != "" || o.APINetwork != "" {
		prog.next("networks")
	}
	if o.IngressNetwork != "" {
		if err := ensureNetwork(ctx, r, o.IngressNetwork, p.Mode == "swarm", false, o.HostIPv6); err != nil {
			return res, err
		}
	}
	if o.APINetwork != "" {
		if err := ensureNetwork(ctx, r, o.APINetwork, p.Mode == "swarm", true, nil); err != nil {
			return res, err
		}
	}
	prev, err := readManifest(p.Dir)
	if err != nil {
		return res, err
	}
	prog.next("write the files")
	if err := backup(p.Dir, prev); err != nil {
		return res, fmt.Errorf("back up previous version: %w", err)
	}
	if err := writeFiles(p.Dir, out.Files, prev); err != nil {
		return res, err
	}
	var pins map[string]string
	var imgs []string
	if o.Lock != nil && o.Resolver != nil {
		prog.next("pin the images")
		imgs, err = images(ctx, r, p.Stack, p.Dir)
		if err == nil {
			resolver := o.Resolver
			if !o.UpdateLock {
				// New entries lock what is running now, so adopting or first
				// locking a stack never changes its images.
				resolver = &runningFirst{r: r, stack: p.Stack, swarm: p.Mode == "swarm", remote: o.Resolver}
			}
			res.LockChanged, res.Unpinned, err = o.Lock.Sync(ctx, resolver, imgs, o.UpdateLock)
		}
		if err != nil {
			res.LockChanged = false
			if prev != nil {
				_ = restore(p.Dir, out.Files, prev)
			}
			return res, fmt.Errorf("pin images: %w", err)
		}
		pins = o.Lock.Images
	}
	// What runs now, so a rollback restores it even for images the previous
	// manifest did not pin: local tags for compose, service digests for swarm
	// (a plain-tag stack deploy would resolve the moved tag at the registry).
	tagsBefore := localTags(ctx, r, imgs)
	rollbackPins := map[string]string{}
	if prev != nil {
		for img, d := range prev.Images {
			rollbackPins[img] = d
		}
		if p.Mode == "swarm" {
			running := (&runningFirst{r: r, stack: p.Stack, swarm: true}).collect(ctx)
			for img, d := range running {
				if _, pinned := rollbackPins[img]; !pinned {
					rollbackPins[img] = d
				}
			}
		}
	}
	var g *guard
	if o.DataSafety != nil && prev != nil && p.Mode != "swarm" {
		prog.next("snapshot the data")
		if g, err = o.DataSafety.take(ctx, p.Stack); err != nil {
			res.LockChanged = false
			_ = restore(p.Dir, out.Files, prev)
			return res, err
		}
	}
	// A rollback that restores data needs data to restore, before any step runs.
	if o.Migration != nil && o.Migration.RequireSnapshot && !g.holdsData() {
		res.LockChanged = false
		rctx := context.WithoutCancel(ctx)
		g.discard(rctx)
		_ = restore(p.Dir, out.Files, prev)
		return res, errors.Join(errors.New("this migration needs a snapshot of the stack's data, but none was taken: start the stack first, and check that its volumes aren't all excluded"), g.startAgain(rctx))
	}
	if o.Migration != nil && g != nil {
		// The steps before the deploy run in the old version, which the
		// snapshot stopped. A database needs a moment to take commands again.
		err = g.startAgain(ctx)
		if err == nil {
			err = waitReady(ctx, r, g.running, o.WaitTimeout)
		}
	}
	if err == nil && o.Migration != nil {
		// Left behind only if NepFleet is killed from here on: the next plan
		// then says the data may be half migrated.
		err = o.Migration.mark(p.Dir)
	}
	if err == nil && o.Migration != nil {
		prog.next("migration steps before the update")
		err = o.Migration.before(ctx, r, p.Stack)
	}
	if err == nil {
		const upText = "pull, start and wait until healthy"
		prog.next(upText)
		// Pulls can take minutes: each one says which image, of how many.
		order := slices.Sorted(maps.Keys(pins)) // as up goes through them
		upCtx := withPullReport(ctx, func(img string) {
			prog.again(fmt.Sprintf("%s: pulling %s (image %d of %d)", upText, img, slices.Index(order, img)+1, len(order)))
		})
		err = up(upCtx, r, p.Stack, p.Mode, p.Dir, pins, o.Migration.healthWait(o.WaitTimeout), out)
	}
	if err == nil && o.Migration != nil {
		prog.next("migration steps after the update")
		err = o.Migration.after(ctx, r, p.Stack)
	}
	if err == nil {
		prog.next("record what runs")
		// The manifest first: if writing it fails, the snapshot is still there.
		if err := writeManifest(p.Dir, out.Files, pins, o); err != nil {
			return res, err
		}
		g.discard(context.WithoutCancel(ctx))
		// The manifest records the new version now, so a mark that can't be
		// removed is one the next plan sees through: no failed apply for it.
		_ = clearMark(p.Dir)
		return res, nil
	}
	res.LockChanged = false // the new pins did not run successfully; never ask to commit them
	var dataNode *DataNodeError
	if errors.As(err, &dataNode) {
		// Refused before docker stack deploy ran: nothing to roll back, only
		// the files to put back.
		if prev != nil {
			if rerr := restore(p.Dir, out.Files, prev); rerr != nil {
				return res, fmt.Errorf("%w; restoring the previous files also failed: %w", err, rerr)
			}
		}
		return res, err
	}
	if prev == nil {
		// Nothing to go back to. Leave it as is for inspection.
		return res, fmt.Errorf("first deploy of %s failed (left as is for inspection, `docker compose -p %s logs`): %w", p.Stack, p.Stack, err)
	}
	if g != nil || o.Migration != nil {
		// The stack was stopped for the snapshot, or a migration has started:
		// finish the rollback even if nepfleet is being stopped, or the stack
		// stays down or on the wrong version.
		ctx = context.WithoutCancel(ctx)
	}
	if g != nil {
		// Nothing may write while the data is restored, including services
		// only the failed version has: stop the whole project first.
		if rerr := g.stopAll(ctx); rerr != nil {
			return res, fmt.Errorf("%w; stopping the failed version before restoring its data failed, the snapshot is kept: %w", err, rerr)
		}
	}
	if rerr := restore(p.Dir, out.Files, prev); rerr != nil {
		return res, fmt.Errorf("%w; restoring the previous files also failed: %w", err, rerr)
	}
	// The new version may have migrated the data: put it back before the
	// previous version starts on it, or leave the stack stopped.
	// With rollback: revert, the template says the previous version copes.
	if o.Migration == nil || o.Migration.RestoreData {
		if rerr := g.restore(ctx); rerr != nil {
			return res, fmt.Errorf("%w; restoring the data snapshot failed, so the stack stays stopped rather than run the previous version on changed data: %w", err, rerr)
		}
		// The data is as before the migration, whatever happens next: no
		// longer half migrated. (Not for a stack that took no snapshot.)
		if g.holdsData() {
			_ = clearMark(p.Dir)
		}
	}
	// The failed attempt may have moved local tags: put back what they were,
	// then re-pin the previous digests on top.
	for img, id := range tagsBefore {
		if _, pinned := prev.Images[img]; !pinned {
			if _, terr := r.Run(ctx, "", "tag", id, img); terr != nil {
				return res, fmt.Errorf("%w; restoring the previous image of %s failed: %w", err, img, terr)
			}
		}
	}
	if rerr := up(ctx, r, p.Stack, p.Mode, p.Dir, rollbackPins, o.WaitTimeout, out); rerr != nil {
		return res, fmt.Errorf("%w; the previous version did not come back up either: %w", err, rerr)
	}
	g.discard(ctx)
	// Back on the previous version, which copes with the data as it is
	// (restored, or rollback: revert): nothing half done.
	_ = clearMark(p.Dir)
	return res, fmt.Errorf("%w: %w", ErrRolledBack, err)
}

// ResolveUpdate returns a copy of l with every image of the rendered stack
// re-resolved to its current registry digest, without touching the stack:
// the files are rendered into a private temporary directory to let compose
// interpolate the image references. Used to show updates before confirming.
func ResolveUpdate(ctx context.Context, r Runner, stack string, out *render.Output, l *lock.Lock, resolver lock.Resolver) (*lock.Lock, []string, error) {
	tmp, err := os.MkdirTemp("", "nepfleet-resolve-")
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }() // MkdirTemp creates it 0700: the env file stays private
	if err := writeFiles(tmp, out.Files, nil); err != nil {
		return nil, nil, err
	}
	imgs, err := images(ctx, r, stack, tmp)
	if err != nil {
		return nil, nil, err
	}
	next := &lock.Lock{Images: map[string]string{}, Template: l.Template} // the template pin stays
	for k, v := range l.Images {
		next.Images[k] = v
	}
	_, skipped, err := next.Sync(ctx, resolver, imgs, true)
	return next, skipped, err
}

// localTags maps each image reference to the image ID its local tag points at.
func localTags(ctx context.Context, r Runner, imgs []string) map[string]string {
	out := map[string]string{}
	for _, img := range imgs {
		if id, err := r.Run(ctx, "", "image", "inspect", "--format", "{{.Id}}", img); err == nil {
			if s := strings.TrimSpace(string(id)); s != "" {
				out[img] = s
			}
		}
	}
	return out
}

// runningFirst resolves an image to the digest that is running now: for
// swarm the digest in the service spec (the manager's local images may be
// stale), for compose the image of the stack's running containers, then the
// local tag, and only then the registry.
type runningFirst struct {
	r       Runner
	stack   string
	swarm   bool
	remote  lock.Resolver
	running map[string]string
}

func (l *runningFirst) Digest(ctx context.Context, img string) (string, error) {
	if l.running == nil {
		l.running = l.collect(ctx)
	}
	if d, ok := l.running[img]; ok {
		return d, nil
	}
	if !l.swarm {
		if d := repoDigest(ctx, l.r, img, img); d != "" {
			return d, nil
		}
	}
	return l.remote.Digest(ctx, img)
}

func (l *runningFirst) collect(ctx context.Context) map[string]string {
	out := map[string]string{}
	if l.swarm {
		names, err := l.r.Run(ctx, "", "service", "ls", "--filter", "label=com.docker.stack.namespace="+l.stack, "--format", "{{.Name}}")
		if err != nil {
			return out
		}
		for _, svc := range strings.Fields(string(names)) {
			spec, err := l.r.Run(ctx, "", "service", "inspect", "--format", "{{.Spec.TaskTemplate.ContainerSpec.Image}}", svc)
			if err != nil {
				continue
			}
			if name, d, ok := strings.Cut(strings.TrimSpace(string(spec)), "@"); ok {
				out[name] = d
			}
		}
		return out
	}
	ids, err := l.r.Run(ctx, "", "ps", "--all", "--quiet", "--filter", "label=com.docker.compose.project="+l.stack)
	if err != nil {
		return out
	}
	for _, id := range strings.Fields(string(ids)) {
		info, err := l.r.Run(ctx, "", "inspect", "--format", "{{.Config.Image}}|{{.Image}}", id)
		if err != nil {
			continue
		}
		img, imageID, _ := strings.Cut(strings.TrimSpace(string(info)), "|")
		if d := repoDigest(ctx, l.r, imageID, img); d != "" {
			out[img] = d
		}
	}
	return out
}

// repoDigest returns the RepoDigest of image (ID or reference) for ref's repository.
func repoDigest(ctx context.Context, r Runner, image, ref string) string {
	want, err := registry.ParseRef(ref)
	if err != nil {
		return ""
	}
	raw, err := r.Run(ctx, "", "image", "inspect", "--format", "{{json .RepoDigests}}", image)
	if err != nil {
		return ""
	}
	var digests []string
	if json.Unmarshal(raw, &digests) != nil {
		return ""
	}
	for _, rd := range digests {
		if got, err := registry.ParseRef(rd); err == nil && got.Host == want.Host && got.Repo == want.Repo {
			return got.Digest
		}
	}
	return ""
}

// images lists the interpolated image references of a stack.
func images(ctx context.Context, r Runner, stack, dir string) ([]string, error) {
	out, err := r.Run(ctx, dir, compose(stack, dir, "config", "--images")...)
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

// pinLocal makes the local tag img point at digest, pulling it if needed.
// Compose then runs exactly that image while its config (and hash) still
// says img, so pinning never recreates containers by itself.
func pinLocal(ctx context.Context, r Runner, img, digest string) error {
	ref, err := registry.ParseRef(img)
	if err != nil {
		return err
	}
	byDigest := ref.Name() + "@" + digest
	want, err := r.Run(ctx, "", "image", "inspect", "--format", "{{.Id}}", byDigest)
	if err != nil {
		if f, ok := ctx.Value(pullKey{}).(func(string)); ok {
			f(img)
		}
		if err := pullImage(ctx, r, byDigest); err != nil {
			return err
		}
		if want, err = r.Run(ctx, "", "image", "inspect", "--format", "{{.Id}}", byDigest); err != nil {
			return err
		}
	}
	if have, err := r.Run(ctx, "", "image", "inspect", "--format", "{{.Id}}", img); err == nil && bytes.Equal(have, want) {
		return nil
	}
	_, err = r.Run(ctx, "", "tag", byDigest, img)
	return err
}

func compose(stack, dir string, args ...string) []string {
	return append([]string{"compose", "--project-name", stack, "--project-directory", dir,
		"--file", filepath.Join(dir, render.ComposeFile), "--env-file", filepath.Join(dir, render.EnvFile)}, args...)
}

// swarmConfig turns the output of docker compose config into what docker stack
// deploy gets (which doesn't read .env, so compose interpolates first), and
// lists the services pinned to the stack's data node.
func swarmConfig(cfg []byte, stack string, pins map[string]string) ([]byte, []string, error) {
	swarmCfg, err := render.ForSwarm(cfg)
	if err != nil {
		return nil, nil, err
	}
	if swarmCfg, err = render.PinImages(swarmCfg, pins); err != nil {
		return nil, nil, err
	}
	return render.PinData(swarmCfg, stack)
}

// up starts the stack and waits until it is healthy. out masks secrets in the
// logs that go into errors; the rollback passes the new version's output too,
// whose secrets are the previous version's unless the apply changed them.
func up(ctx context.Context, r Runner, stack, mode, dir string, pins map[string]string, wait time.Duration, out *render.Output) error {
	if mode != "swarm" {
		for _, img := range slices.Sorted(maps.Keys(pins)) {
			if err := pinLocal(ctx, r, img, pins[img]); err != nil {
				return fmt.Errorf("pin %s: %w", img, err)
			}
		}
		mask := func(s string) string { return string(out.MaskSecrets([]byte(s))) }
		return upCompose(ctx, r, stack, dir, wait, mask)
	}
	// Swarm needs nothing like upCompose: render.ForSwarm turns a run-once
	// service into a job, and docker stack deploy waits until it completed.
	cfg, err := r.Run(ctx, dir, compose(stack, dir, "config", "--format", "yaml")...)
	if err != nil {
		return err
	}
	swarmCfg, pinned, err := swarmConfig(cfg, stack, pins)
	if err != nil {
		return err
	}
	if len(pinned) > 0 {
		if err := ensureDataNode(ctx, r, stack, pinned); err != nil {
			return err
		}
	}
	path := filepath.Join(dir, metaDir, "stack.yaml")
	if err := os.WriteFile(path, swarmCfg, 0o600); err != nil {
		return err
	}
	// --detach=false waits until the services converge, which a service that
	// can't be placed (a constraint no node meets) never does: give up after
	// the apply's wait. Stopping the client leaves the deploy itself running.
	dctx, cancel := ctx, context.CancelFunc(func() {})
	if wait > 0 {
		dctx, cancel = context.WithTimeout(ctx, wait)
	}
	defer cancel()
	_, err = r.Run(dctx, dir, "stack", "deploy", "--detach=false", "--prune", "--with-registry-auth", "--compose-file", path, stack)
	if dctx.Err() != nil && ctx.Err() == nil {
		return fmt.Errorf("%s did not converge within %s: docker stack ps %s says why", stack, wait, stack)
	}
	return err
}

// progress counts Apply's phases for Options.Progress.
type progress struct {
	report      func(step, steps int, text string)
	step, steps int
}

// newProgress counts the phases this apply will run, the same conditions
// as Apply's: networks, files, pins, snapshot, migration, up, record.
func newProgress(o Options, p *Plan, hadManifest bool) *progress {
	n := 3 // files, up, record
	if o.IngressNetwork != "" || o.APINetwork != "" {
		n++
	}
	if o.Lock != nil && o.Resolver != nil {
		n++
	}
	if o.DataSafety != nil && hadManifest && p.Mode != "swarm" {
		n++
	}
	if o.Migration != nil {
		n += 2
	}
	return &progress{report: o.Progress, steps: n}
}

func (g *progress) next(text string) {
	if g.report == nil || g.step >= g.steps {
		return
	}
	g.step++
	g.report(g.step, g.steps, text)
}

// again says more about the phase that runs, as the same step.
func (g *progress) again(text string) {
	if g.report == nil || g.step == 0 {
		return
	}
	g.report(g.step, g.steps, text)
}

type pullKey struct{}

// withPullReport has pinLocal call f with each image it has to pull.
func withPullReport(ctx context.Context, f func(img string)) context.Context {
	return context.WithValue(ctx, pullKey{}, f)
}

func ensureNetwork(ctx context.Context, r Runner, name string, swarm, internal bool, ipv6 func(context.Context) bool) error {
	if _, err := r.Run(ctx, "", "network", "inspect", name); err == nil {
		return nil
	}
	args := []string{"network", "create"}
	if swarm {
		args = append(args, "--driver", "overlay", "--attachable")
	}
	if internal {
		args = append(args, "--internal")
	}
	// The ingress network of a Compose host with public IPv6 has IPv6 too
	// (Docker picks a ULA subnet): Caddy then reaches out over IPv6 as the
	// host, so it can keep AAAA records, and sees IPv6 clients as they are.
	// Without IPv6 on the host it would gain nothing. A daemon that refuses
	// gets the network without it, as before.
	if !swarm && !internal && (ipv6 == nil || ipv6(ctx)) {
		if _, err := r.Run(ctx, "", append(append(args, "--ipv6"), name)...); err == nil {
			return nil
		}
	}
	_, err := r.Run(ctx, "", append(args, name)...)
	return err
}

// fileMode keeps the env file (it holds secrets) private.
func fileMode(path string) os.FileMode {
	if path == render.EnvFile {
		return 0o600
	}
	return 0o644
}

func writeFiles(dir string, files map[string][]byte, prev *Manifest) error {
	// Rendered files can hold secrets, and containers with another user must
	// read them (0644). So the directory keeps other users of the host out;
	// bind mounts still work, as the Docker daemon resolves them.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a directory: needs its execute bit
		return err
	}
	// Everything through a root at the directory: a container that bind-mounts
	// a folder of it may have swapped a path for a symbolic link, and nothing
	// may resolve outside it.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for path, content := range files {
		if !filepath.IsLocal(path) {
			return fmt.Errorf("refusing to write outside the stack directory: %s", path)
		}
		if d := filepath.Dir(path); d != "." {
			if err := root.MkdirAll(d, 0o755); err != nil { //nolint:gosec // bind-mounted into containers
				return err
			}
		}
		if err := root.WriteFile(path, content, fileMode(path)); err != nil {
			return err
		}
	}
	if prev != nil {
		for _, path := range prev.Files {
			if _, ok := files[path]; !ok && filepath.IsLocal(path) {
				if err := root.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
		}
	}
	return nil
}

// backup copies the managed files of the current version to .nepfleet/prev.
func backup(dir string, man *Manifest) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Through a root at the directory, as writeFiles.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	prevDir := filepath.Join(metaDir, "prev")
	if err := root.RemoveAll(prevDir); err != nil {
		return err
	}
	if man == nil {
		return root.MkdirAll(metaDir, 0o700)
	}
	for _, path := range man.Files {
		if !filepath.IsLocal(path) {
			continue
		}
		raw, err := root.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		dst := filepath.Join(prevDir, path)
		if err := root.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		if err := root.WriteFile(dst, raw, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// restore puts the backed-up version back and removes files it did not have.
func restore(dir string, current map[string][]byte, prev *Manifest) error {
	files := map[string][]byte{}
	if len(prev.Files) == 0 {
		// Nothing was backed up, so no prev folder: only remove what's new.
		return writeFiles(dir, files, currentManifestOf(current))
	}
	root, err := os.OpenRoot(filepath.Join(dir, metaDir, "prev"))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, path := range prev.Files {
		raw, err := root.ReadFile(path)
		if err != nil {
			return err
		}
		files[path] = raw
	}
	return writeFiles(dir, files, currentManifestOf(current))
}

// currentManifestOf lists the files just written, for writeFiles to remove
// those the restored version doesn't have.
func currentManifestOf(current map[string][]byte) *Manifest {
	m := &Manifest{}
	for path := range current {
		m.Files = append(m.Files, path)
	}
	return m
}

func writeManifest(dir string, files map[string][]byte, pins map[string]string, o Options) error {
	m := Manifest{Commit: o.Commit, Dirty: o.Dirty, Images: pins, Template: o.Template, TemplateVersion: o.TemplateVersion}
	for path := range files {
		m.Files = append(m.Files, path)
	}
	sort.Strings(m.Files)
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	// Whole or not at all: an empty manifest after a full disk would make
	// the stack look never applied, with nothing to roll back to.
	return atomicfile.WriteFile(filepath.Join(dir, metaDir, "manifest.json"), raw, 0o600)
}

// Adopt records out as already applied without touching any container: an
// imported stack's running containers are the applied state, so the first
// plan after an import is empty. Refuses if the stack was applied before.
// pins are the digests known to run; nil leaves finding them to the next apply.
func Adopt(dir string, out *render.Output, pins map[string]string) error {
	if m, err := readManifest(dir); err != nil {
		return err
	} else if m != nil {
		return fmt.Errorf("%s is already managed", dir)
	}
	if err := os.MkdirAll(filepath.Join(dir, metaDir), 0o700); err != nil {
		return err
	}
	if err := writeFiles(dir, out.Files, nil); err != nil {
		return err
	}
	return writeManifest(dir, out.Files, pins, Options{})
}

// RecordVersion notes a template version whose files are the same as what runs:
// no apply happens then, but migrations must start from the right version.
func RecordVersion(dir, tpl, version string) error {
	m, err := readManifest(dir)
	if err != nil || m == nil || (m.Template == tpl && m.TemplateVersion == version) {
		return err
	}
	m.Template, m.TemplateVersion = tpl, version
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(dir, metaDir, "manifest.json"), raw, 0o600)
}

// Applied returns the manifest of the last successful apply, or nil.
func Applied(dir string) (*Manifest, error) { return readManifest(dir) }

// tail keeps the last n non-empty lines: compose prints progress first and
// the reason for a failure last.
func tail(s string, n int) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines[max(0, len(lines)-n):], " | ")
}

// hasManifest reports a previous apply in dir (what readManifest finds).
func hasManifest(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, metaDir, "manifest.json"))
	return err == nil
}

// DataNodeError is why NepFleet won't choose the node for a swarm stack's
// data itself: a person has to. Nothing is deployed when it is returned.
type DataNodeError struct{ Reason string }

func (e *DataNodeError) Error() string { return e.Reason }

// ensureDataNode puts the stack's data label (render.DataLabel) on one node,
// once. For a stack that exists, the node where its pinned services' tasks
// run, so it keeps its data; for a new stack, the node NepFleet runs on.
// Whenever that isn't clear (data spread over nodes, no task to tell, a
// label set by hand to another value), a person decides.
func ensureDataNode(ctx context.Context, r Runner, stack string, services []string) error {
	label := render.DataLabel(stack)
	howTo := fmt.Sprintf("put the label on the node that holds its volumes: docker node update --label-add %s=true <node>", label)
	out, err := r.Run(ctx, "", "node", "ls", "--filter", "node.label="+label, "--format", "{{.ID}}")
	if err != nil {
		return fmt.Errorf("finding the node with %s's data: %w", stack, err)
	}
	if ids := strings.Fields(string(out)); len(ids) > 0 {
		if len(ids) > 1 {
			return &DataNodeError{fmt.Sprintf("%d nodes carry %s, so %s's pinned services could start on either: keep it on one node only", len(ids), label, stack)}
		}
		v, err := r.Run(ctx, "", "node", "inspect", "--format", "{{index .Spec.Labels \""+label+"\"}}", ids[0])
		if err != nil {
			return fmt.Errorf("reading %s: %w", label, err)
		}
		if strings.TrimSpace(string(v)) != "true" {
			return &DataNodeError{fmt.Sprintf("node %s carries %s=%s, but the constraint needs true: %s", ids[0], label, strings.TrimSpace(string(v)), howTo)}
		}
		return nil
	}
	// Whether the stack exists at all decides between "new" and "find it".
	existing, err := r.Run(ctx, "", "service", "ls", "--filter", "label=com.docker.stack.namespace="+stack, "--quiet")
	if err != nil {
		return fmt.Errorf("listing %s's services: %w", stack, err)
	}
	var node string
	if strings.TrimSpace(string(existing)) == "" {
		id, err := r.Run(ctx, "", "info", "--format", "{{.Swarm.NodeID}}")
		if err != nil {
			return fmt.Errorf("finding this swarm node: %w", err)
		}
		if strings.TrimSpace(string(id)) == "" {
			return errors.New("finding this swarm node: docker info names none (is this node in the swarm?)")
		}
		node = strings.TrimSpace(string(id))
	} else {
		nodes := map[string]bool{}
		for _, s := range services {
			tasks, err := r.Run(ctx, "", "service", "ps", stack+"_"+s, "--filter", "desired-state=running", "--quiet", "--no-trunc")
			if err != nil {
				continue // a service the stack doesn't have yet: its tasks can't tell
			}
			ids := strings.Fields(string(tasks))
			if len(ids) == 0 {
				continue
			}
			on, err := r.Run(ctx, "", append([]string{"inspect", "--format", "{{.NodeID}}"}, ids...)...)
			if err != nil {
				return fmt.Errorf("finding where %s runs: %w", stack+"_"+s, err)
			}
			for _, n := range strings.Fields(string(on)) {
				nodes[n] = true
			}
		}
		switch len(nodes) {
		case 0:
			return &DataNodeError{fmt.Sprintf("%s runs, but none of its services with local volumes has a running task to tell where their data is: %s", stack, howTo)}
		case 1:
			for n := range nodes {
				node = n
			}
		default:
			return &DataNodeError{fmt.Sprintf("%s's services with local volumes run on several nodes (%s), so their data is spread across them: move it to one node, then %s",
				stack, strings.Join(slices.Sorted(maps.Keys(nodes)), ", "), howTo)}
		}
	}
	if _, err := r.Run(ctx, "", "node", "update", "--label-add", label+"=true", node); err != nil {
		return fmt.Errorf("marking the node for %s's data: %w", stack, err)
	}
	return nil
}
