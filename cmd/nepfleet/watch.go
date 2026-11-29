// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Serraniel/nepfleet/internal/notify"
)

// dockerEvent is the part of `docker events --format '{{json .}}'` used.
type dockerEvent struct {
	Action string `json:"Action"`
	Actor  struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`
	TimeNano int64 `json:"timeNano"`
}

// watcher turns container events into notifications: OOM kills, crashes,
// crash loops and failed health checks. Stops NepFleet, Docker or a person
// asked for (a kill event shortly before, or exit codes 0 and 143) are not
// crashes. Each kind of problem is reported at most once per container per
// quiet period.
//
// A reported problem gets its recovery: container.healthy when the health
// check passes again, container.recovered when a container that crashed,
// crash-looped or ran out of memory has kept running for ten minutes. The
// quiet period never holds a recovery back, and there is none without a
// reported problem before it.
type watcher struct {
	mu      sync.Mutex
	quiet   time.Duration
	window  time.Duration // crash loop: loopAfter crashes within window
	loop    int
	stable  time.Duration // running this long after a crash is a recovery
	logs    func(id string) string
	sent    map[string]time.Time
	crashes map[string][]time.Time
	killed  map[string]time.Time
	oomed   map[string]time.Time
	// Reported problems still waiting for their recovery, by container ID.
	unhealthy map[string]subject
	crashed   map[string]*crashState
}

// subject is the container an event is about.
type subject struct{ name, stack string }

// crashState is a reported crash: since when the container runs again, if it does.
type crashState struct {
	subject
	running time.Time
}

func newWatcher(logs func(string) string) *watcher {
	return &watcher{quiet: 30 * time.Minute, window: 10 * time.Minute, loop: 3, stable: 10 * time.Minute, logs: logs,
		sent: map[string]time.Time{}, crashes: map[string][]time.Time{}, killed: map[string]time.Time{}, oomed: map[string]time.Time{},
		unhealthy: map[string]subject{}, crashed: map[string]*crashState{}}
}

func recovery(kind, title, msg string, s subject) notify.Event {
	return notify.Event{Name: "container." + kind, Severity: notify.Info, Stack: s.stack, Subject: s.name, Title: title, Message: msg}
}

// tick reports containers that have run for stable since their reported crash.
func (w *watcher) tick(now time.Time) []notify.Event {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []notify.Event
	for id, c := range w.crashed {
		if c.running.IsZero() || now.Sub(c.running) < w.stable {
			continue
		}
		delete(w.crashed, id)
		out = append(out, recovery("recovered", c.name+" is running again",
			fmt.Sprintf("%s has been running for %s since it crashed.", c.name, w.stable), c.subject))
	}
	return out
}

func (w *watcher) process(ev dockerEvent, now time.Time) []notify.Event {
	w.mu.Lock()
	defer w.mu.Unlock()
	id := ev.Actor.ID
	attrs := ev.Actor.Attributes
	name := strings.TrimPrefix(attrs["name"], "/")
	stack := attrs["com.docker.compose.project"]
	if stack == "" {
		stack = attrs["com.docker.stack.namespace"]
	}
	sub := subject{name: name, stack: stack}
	mk := func(kind, severity, title, msg string) []notify.Event {
		key := id + "/" + kind
		if t, ok := w.sent[key]; ok && now.Sub(t) < w.quiet {
			return nil
		}
		w.sent[key] = now
		switch kind {
		case "unhealthy":
			w.unhealthy[id] = sub
		case "oom", "crashed", "crash_loop":
			w.crashed[id] = &crashState{subject: sub}
		}
		if w.logs != nil {
			if l := strings.TrimSpace(w.logs(id)); l != "" {
				msg += "\n\nLast log lines:\n" + l
			}
		}
		return []notify.Event{{Name: "container." + kind, Severity: severity, Stack: stack, Subject: name, Title: title, Message: msg}}
	}
	switch {
	case ev.Action == "kill":
		w.killed[id] = now
	case ev.Action == "start":
		if c, ok := w.crashed[id]; ok {
			c.running = now
		}
	case ev.Action == "destroy":
		// Gone: no recovery to wait for. A container made again has a new ID.
		delete(w.unhealthy, id)
		delete(w.crashed, id)
	case ev.Action == "oom":
		w.oomed[id] = now
		if c, ok := w.crashed[id]; ok {
			c.running = time.Time{}
		}
		return mk("oom", notify.Error, name+" ran out of memory", fmt.Sprintf("The kernel killed %s for using too much memory. Raise its memory limit or find the leak.", name))
	case strings.HasPrefix(ev.Action, "health_status: unhealthy"):
		return mk("unhealthy", notify.Warning, name+" is unhealthy", fmt.Sprintf("The health check of %s fails.", name))
	case strings.HasPrefix(ev.Action, "health_status: healthy"):
		s, ok := w.unhealthy[id]
		if !ok {
			return nil
		}
		delete(w.unhealthy, id)
		return []notify.Event{recovery("healthy", s.name+" is healthy again", fmt.Sprintf("The health check of %s passes again.", s.name), s)}
	case ev.Action == "die":
		if c, ok := w.crashed[id]; ok {
			c.running = time.Time{} // not running: no recovery yet
		}
		code := attrs["exitCode"]
		if t, ok := w.oomed[id]; ok && now.Sub(t) < time.Minute {
			return nil // reported as OOM already
		}
		if t, ok := w.killed[id]; ok && now.Sub(t) < time.Minute {
			return nil // stopped on purpose (docker stop, apply, a restart)
		}
		if code == "0" || code == "143" {
			return nil
		}
		recent := []time.Time{now}
		for _, t := range w.crashes[id] {
			if now.Sub(t) < w.window {
				recent = append(recent, t)
			}
		}
		w.crashes[id] = recent
		if len(recent) >= w.loop {
			return mk("crash_loop", notify.Error, name+" keeps crashing", fmt.Sprintf("%s exited with code %s, %d times in %s.", name, code, len(recent), w.window))
		}
		return mk("crashed", notify.Warning, name+" crashed", fmt.Sprintf("%s exited with code %s.", name, code))
	}
	return nil
}

// cmdWatch: nepfleet watch — follows Docker's events on this host and sends
// container problems to the fleet's notification channels until stopped.
func cmdWatch(args []string, stdout, stderr io.Writer) error {
	var c common
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c.register(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	e, err := c.open()
	if err != nil {
		return err
	}
	n, err := e.notifier()
	if err != nil {
		return err
	}
	if n == nil {
		fmt.Fprintln(stderr, "no notification channels in fleet.yaml: problems are only printed")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logs := func(id string) string {
		out, _ := exec.CommandContext(ctx, "docker", "logs", "--tail", "15", id).CombinedOutput() //nolint:gosec // a container ID from Docker
		const maxLen = 1500
		if len(out) > maxLen {
			out = out[len(out)-maxLen:]
		}
		return string(out)
	}
	w := newWatcher(logs)
	cmd := exec.CommandContext(ctx, "docker", "events", "--format", "{{json .}}", "--filter", "type=container",
		"--filter", "event=die", "--filter", "event=oom", "--filter", "event=kill", "--filter", "event=health_status",
		"--filter", "event=start", "--filter", "event=destroy")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("docker events: %w", err)
	}
	fmt.Fprintf(stderr, "watching containers on %s\n", e.host)
	// Refused outbound connections of stacks in egress mode enforce.
	go watchDenials(ctx, c, n, stdout)
	// The fleet's other machines, Swarm nodes and this host's OS updates.
	go watchHosts(ctx, c, n, stdout, stderr)
	// Containers that crashed and have kept running since are recovered.
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				for _, msg := range w.tick(now) {
					fmt.Fprintf(stdout, "%s %s: %s\n", now.Format(time.RFC3339), msg.Name, msg.Title)
					e.emit(n, stdout, msg)
				}
			}
		}
	}()
	if n != nil {
		// The digest goes out when quiet hours end, even if nothing else happens.
		go func() {
			tick := time.NewTicker(time.Minute)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					e.sendDigests(n, stdout)
				}
			}
		}()
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var ev dockerEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		for _, msg := range w.process(ev, time.Now()) {
			fmt.Fprintf(stdout, "%s %s: %s\n", time.Now().Format(time.RFC3339), msg.Name, msg.Title)
			e.emit(n, stdout, msg)
		}
	}
	if err := cmd.Wait(); err != nil && !errors.Is(ctx.Err(), context.Canceled) {
		return fmt.Errorf("docker events: %w", err)
	}
	return nil
}
