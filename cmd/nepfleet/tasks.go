// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Serraniel/nepfleet/internal/api"
	"github.com/Serraniel/nepfleet/internal/fleet"
	"github.com/Serraniel/nepfleet/internal/notify"
)

// taskRun is what a task's last run did, kept in <state>/tasks/<stack>/<task>.json.
type taskRun struct {
	Started  time.Time `json:"started"`
	Duration string    `json:"duration"`
	OK       bool      `json:"ok"`
	Exit     int       `json:"exit"`
	// Error says why it didn't run, or why it failed beyond its exit code.
	Error string `json:"error,omitempty"`
	// Output is the end of what it printed.
	Output string `json:"output"`
	By     string `json:"by"`
}

// taskOutputKeep bounds what a run's record keeps of its output.
const taskOutputKeep = 4 << 10

func taskRunPath(stateDir, stack, task string) string {
	return filepath.Join(stateDir, "tasks", stack, task+".json")
}

func lastTaskRun(stateDir, stack, task string) (*taskRun, error) {
	raw, err := os.ReadFile(taskRunPath(stateDir, stack, task)) //nolint:gosec // our own state, names checked by fleet
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var r taskRun
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func saveTaskRun(stateDir, stack, task string, r taskRun) error {
	path := taskRunPath(stateDir, stack, task)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// taskContainer is a running container of the stack's service.
func taskContainer(ctx context.Context, stack, service string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", "ps", "-q", //nolint:gosec // fixed program, checked names
		"--filter", "label=com.docker.compose.project="+stack,
		"--filter", "label=com.docker.compose.service="+service).Output()
	if err != nil {
		return "", fmt.Errorf("listing containers: %w", cmdErr(err))
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return "", fmt.Errorf("no container of service %s runs", service)
	}
	return ids[0], nil
}

// runTask runs t in a running container of its service, records the run,
// and on failure sends task.failed.
func runTask(ctx context.Context, e *env, s *fleet.Stack, t fleet.Task, by string, log io.Writer) taskRun {
	stack := s.Metadata.Name
	run := taskRun{Started: time.Now().UTC(), By: by}
	ctx, cancel := context.WithTimeout(ctx, t.TimeoutOr())
	defer cancel()
	id, err := taskContainer(ctx, stack, t.Service)
	if err == nil {
		var out bytes.Buffer
		w := &capped{w: &out, left: 1 << 20}
		cmd := exec.CommandContext(ctx, "docker", append([]string{"exec", id}, t.Command...)...) //nolint:gosec // the fleet's own command, no shell
		cmd.Stdout, cmd.Stderr = w, w
		err = cmd.Run()
		run.Output = tail(out.String(), taskOutputKeep)
		var exit *exec.ExitError
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			err = fmt.Errorf("stopped after %s (its timeout)", t.TimeoutOr())
		case errors.As(err, &exit):
			run.Exit = exit.ExitCode()
			err = fmt.Errorf("exited with %d", run.Exit)
		}
	}
	run.Duration = time.Since(run.Started).Round(time.Second).String()
	run.OK = err == nil
	if err != nil {
		run.Error = err.Error()
	}
	if serr := saveTaskRun(e.stateDir, stack, t.Name, run); serr != nil {
		fmt.Fprintf(log, "task %s/%s: recording the run: %v\n", stack, t.Name, serr)
	}
	if run.OK {
		fmt.Fprintf(log, "task %s/%s: done in %s\n", stack, t.Name, run.Duration)
		return run
	}
	fmt.Fprintf(log, "task %s/%s: %s\n", stack, t.Name, run.Error)
	n, nerr := e.notifier()
	if nerr != nil {
		n = nil
	}
	msg := run.Error
	if run.Output != "" {
		msg += ": " + tail(strings.TrimSpace(run.Output), 300)
	}
	e.emit(n, log, notify.Event{Name: "task.failed", Severity: notify.Warning, Stack: stack,
		Title: fmt.Sprintf("Task %s of %s failed", t.Name, stack), Message: msg})
	return run
}

// capped writes up to left bytes, then drops the rest.
type capped struct {
	w    io.Writer
	left int
}

func (c *capped) Write(p []byte) (int, error) {
	n := len(p)
	if c.left > 0 {
		k := min(len(p), c.left)
		if _, err := c.w.Write(p[:k]); err != nil {
			return 0, err
		}
		c.left -= k
	}
	return n, nil
}

// tail is the last n bytes of s, at a line start where it can.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	if i := strings.IndexByte(s, '\n'); i >= 0 && i < len(s)-1 {
		s = s[i+1:]
	}
	return "…\n" + s
}

// taskLoop runs the tasks of this host's stacks when they are due, for
// nepfleet serve. A task that never ran counts from when serve started, so
// a restart doesn't run everything at once.
type taskLoop struct {
	c       common
	log     io.Writer
	started time.Time
	mu      sync.Mutex
	running map[string]bool
}

func (l *taskLoop) run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			l.round(ctx, now)
		}
	}
}

func (l *taskLoop) round(ctx context.Context, now time.Time) {
	e, err := l.c.open()
	if err != nil {
		return
	}
	stacks, err := e.fleet.Stacks()
	if err != nil {
		return
	}
	for _, s := range stacks {
		if len(s.Spec.Tasks) == 0 || (s.Spec.Target != "local" && s.Spec.Target != e.host) || s.Spec.Mode == "swarm" {
			continue
		}
		for _, t := range s.Spec.Tasks {
			key := s.Metadata.Name + "/" + t.Name
			// From the last run, so one missed while serve was down runs
			// once it's back; never run: from serve's start.
			last := l.started
			if r, err := lastTaskRun(e.stateDir, s.Metadata.Name, t.Name); err == nil && r != nil {
				last = r.Started
			}
			if now.Before(t.Next(last)) || !l.claim(key) {
				continue
			}
			go func() {
				defer l.release(key)
				runTask(ctx, e, s, t, "schedule", l.log)
			}()
		}
	}
}

// start runs a task now for the API, as a job; the loop won't start it
// meanwhile, nor it a second time.
func (l *taskLoop) start(ctx context.Context, stack, task, by string) (func(io.Writer) error, error) {
	e, err := l.c.open()
	if err != nil {
		return nil, err
	}
	s, err := e.fleet.LoadStack(stack)
	if err != nil {
		return nil, api.ErrNotFound
	}
	i := slices.IndexFunc(s.Spec.Tasks, func(t fleet.Task) bool { return t.Name == task })
	if i < 0 {
		return nil, api.ErrNotFound
	}
	if s.Spec.Target != "local" && s.Spec.Target != e.host {
		return nil, api.InvalidError{Reason: fmt.Sprintf("%s runs on %s: run its tasks from the NepFleet there", stack, s.Spec.Target)}
	}
	key := stack + "/" + task
	if !l.claim(key) {
		return nil, api.ErrBusy
	}
	t := s.Spec.Tasks[i]
	return func(w io.Writer) error {
		defer l.release(key)
		fmt.Fprintf(w, "%s: %s in %s\n", t.Name, strings.Join(t.Command, " "), t.Service)
		r := runTask(ctx, e, s, t, by, io.Discard)
		fmt.Fprint(w, r.Output)
		if !r.OK {
			return errors.New(r.Error)
		}
		fmt.Fprintf(w, "\n%s: done in %s\n", t.Name, r.Duration)
		return nil
	}, nil
}

// tasksAPI is GET /api/v1/stacks/{name}/tasks.
func tasksAPI(c common, stack string) ([]api.TaskInfo, error) {
	e, err := c.open()
	if err != nil {
		return nil, err
	}
	s, err := e.fleet.LoadStack(stack)
	if err != nil {
		return nil, api.ErrNotFound
	}
	out := []api.TaskInfo{}
	now := time.Now()
	for _, t := range s.Spec.Tasks {
		info := api.TaskInfo{Name: t.Name, Service: t.Service, Command: t.Command, Schedule: t.Schedule()}
		base := now
		if r, err := lastTaskRun(e.stateDir, stack, t.Name); err == nil && r != nil {
			info.Last = &api.TaskRun{Started: r.Started, Duration: r.Duration, OK: r.OK, Exit: r.Exit, Error: r.Error, Output: r.Output, By: r.By}
			base = r.Started
		}
		info.Next = t.Next(base)
		if info.Next.Before(now) {
			info.Next = now // overdue: the next round runs it
		}
		out = append(out, info)
	}
	return out, nil
}

func (l *taskLoop) claim(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.running[key] {
		return false
	}
	l.running[key] = true
	return true
}

func (l *taskLoop) release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.running, key)
}

// cmdTask: nepfleet task list <stack> | run <stack> <task>.
func cmdTask(args []string, stdout, stderr io.Writer) error {
	const usage = "usage: nepfleet task list <stack> | task run <stack> <task>"
	if len(args) == 0 {
		return errors.New(usage)
	}
	var c common
	fs := flag.NewFlagSet("task "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	c.register(fs)
	pos, err := parseInterspersed(fs, args[1:])
	if err != nil {
		return err
	}
	e, err := c.open()
	if err != nil {
		return err
	}
	switch {
	case args[0] == "list" && len(pos) == 1:
		s, err := e.fleet.LoadStack(pos[0])
		if err != nil {
			return err
		}
		if len(s.Spec.Tasks) == 0 {
			fmt.Fprintf(stdout, "%s has no tasks (spec.tasks in its stack.yaml)\n", pos[0])
			return nil
		}
		for _, t := range s.Spec.Tasks {
			fmt.Fprintf(stdout, "%s: %s in %s, %s\n", t.Name, strings.Join(t.Command, " "), t.Service, t.Schedule())
			r, err := lastTaskRun(e.stateDir, pos[0], t.Name)
			switch {
			case err != nil:
				fmt.Fprintf(stdout, "  last run: can't tell: %v\n", err)
			case r == nil:
				fmt.Fprintln(stdout, "  never ran")
			case r.OK:
				fmt.Fprintf(stdout, "  last run: %s, ok in %s (%s)\n", r.Started.Local().Format("2006-01-02 15:04"), r.Duration, r.By)
			default:
				fmt.Fprintf(stdout, "  last run: %s, failed: %s (%s)\n", r.Started.Local().Format("2006-01-02 15:04"), r.Error, r.By)
			}
		}
		return nil
	case args[0] == "run" && len(pos) == 2:
		s, err := e.fleet.LoadStack(pos[0])
		if err != nil {
			return err
		}
		for _, t := range s.Spec.Tasks {
			if t.Name != pos[1] {
				continue
			}
			r := runTask(context.Background(), e, s, t, "cli", io.Discard)
			fmt.Fprint(stdout, r.Output)
			if !r.OK {
				return fmt.Errorf("%s: %s", t.Name, r.Error)
			}
			fmt.Fprintf(stdout, "%s: done in %s\n", t.Name, r.Duration)
			return nil
		}
		return fmt.Errorf("%s has no task %q", pos[0], pos[1])
	}
	return errors.New(usage)
}
