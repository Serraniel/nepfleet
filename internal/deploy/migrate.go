// SPDX-License-Identifier: AGPL-3.0-or-later

package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Serraniel/nepfleet/internal/template"
)

// PlannedMigration is a migration as a plan shows it.
type PlannedMigration struct {
	From        string   `json:"from"`
	To          string   `json:"to"`
	Description string   `json:"description,omitempty"`
	Backup      string   `json:"backup"`
	Rollback    string   `json:"rollback"`
	Steps       []string `json:"steps"`
}

// Migration is what Apply runs around the new version's start.
type Migration struct {
	// Before runs in the old version, After in the new one.
	Before, After []template.Step
	// RestoreData puts the snapshot back on failure (rollback: restore).
	RestoreData bool
	// RequireSnapshot refuses to start without data in the snapshot.
	RequireSnapshot bool
	// DeployTimeout is the deploy step's timeout: the new version's health
	// wait, when longer than the apply's.
	DeployTimeout time.Duration
	Log           io.Writer
}

// healthWait is how long the new version may take to become healthy.
func (m *Migration) healthWait(wait time.Duration) time.Duration {
	if m == nil {
		return wait
	}
	return max(wait, m.DeployTimeout)
}

// NewMigration splits a template's steps at its deploy step; without one, the
// new version starts last.
func NewMigration(m template.Migration, log io.Writer) *Migration {
	restores := m.Rollback == "restore"
	mg := &Migration{Before: m.Steps, RestoreData: restores, RequireSnapshot: restores || m.Backup == "required", Log: log}
	for i, s := range m.Steps {
		if s.Deploy {
			mg.Before, mg.After = m.Steps[:i], m.Steps[i+1:]
			mg.DeployTimeout = s.StepTimeout()
			break
		}
	}
	return mg
}

func (m *Migration) before(ctx context.Context, r Runner, stack string) error {
	if m == nil {
		return nil
	}
	return m.run(ctx, r, stack, m.Before)
}

func (m *Migration) after(ctx context.Context, r Runner, stack string) error {
	if m == nil {
		return nil
	}
	return m.run(ctx, r, stack, m.After)
}

func (m *Migration) run(ctx context.Context, r Runner, stack string, steps []template.Step) error {
	for _, s := range steps {
		name := s.Name
		if name == "" {
			name = strings.Join(s.Run, " ")
		}
		if m.Log != nil {
			fmt.Fprintf(m.Log, "%s: migration step: %s\n", stack, name)
		}
		if err := runStep(ctx, r, stack, s); err != nil {
			return fmt.Errorf("migration step %q: %w", name, err)
		}
	}
	return nil
}

// waitReady waits for containers with a health check to be healthy. Those without
// one count as ready: nothing says otherwise.
func waitReady(ctx context.Context, r Runner, ids []string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	const format = "{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}"
	for _, id := range ids {
		for {
			out, err := r.Run(ctx, "", "inspect", "--format", format, id)
			if err != nil {
				return err
			}
			status := strings.TrimSpace(string(out))
			if status == "none" || status == "healthy" {
				break
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("container %s is %s after restarting for the migration", id, status)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
	}
	return nil
}

// runStep runs a command in a container of the stack, and only there. It finds
// the container by its labels, not through compose: before the deploy, the files
// on disk already describe the new version.
func runStep(ctx context.Context, r Runner, stack string, s template.Step) error {
	out, err := r.Run(ctx, "", "ps", "-q", "--filter", "status=running",
		"--filter", "label=com.docker.compose.oneoff=False",
		"--filter", "label=com.docker.compose.project="+stack,
		"--filter", "label=com.docker.compose.service="+s.Service)
	if err != nil {
		return err
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return fmt.Errorf("service %s is not running", s.Service)
	}
	if d := s.StepTimeout(); d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	_, err = r.Run(ctx, "", append([]string{"exec", ids[0]}, s.Run...)...)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("still running after its timeout of %s: %w", s.Timeout, err)
	}
	return err
}
