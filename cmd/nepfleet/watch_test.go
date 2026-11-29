// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"strings"
	"testing"
	"time"
)

func ev(action, id string, attrs map[string]string) dockerEvent {
	var e dockerEvent
	e.Action = action
	e.Actor.ID = id
	e.Actor.Attributes = map[string]string{"name": "web-1", "com.docker.compose.project": "web"}
	for k, v := range attrs {
		e.Actor.Attributes[k] = v
	}
	return e
}

func TestWatcher(t *testing.T) {
	w := newWatcher(func(string) string { return "panic: boom" })
	now := time.Date(2026, 11, 7, 9, 0, 0, 0, time.UTC)
	got := w.process(ev("die", "a", map[string]string{"exitCode": "1"}), now)
	if len(got) != 1 || got[0].Name != "container.crashed" || got[0].Stack != "web" || !strings.Contains(got[0].Message, "panic: boom") {
		t.Fatalf("crash: %+v", got)
	}
	// A second crash right away is not repeated; the third within the window is a loop.
	if got := w.process(ev("die", "a", map[string]string{"exitCode": "1"}), now.Add(time.Minute)); len(got) != 0 {
		t.Errorf("repeated: %+v", got)
	}
	if got := w.process(ev("die", "a", map[string]string{"exitCode": "1"}), now.Add(2*time.Minute)); len(got) != 1 || got[0].Name != "container.crash_loop" {
		t.Errorf("loop: %+v", got)
	}
	// Stops on purpose are not crashes.
	w.process(ev("kill", "b", nil), now)
	if got := w.process(ev("die", "b", map[string]string{"exitCode": "137"}), now.Add(5*time.Second)); len(got) != 0 {
		t.Errorf("a killed container: %+v", got)
	}
	if got := w.process(ev("die", "c", map[string]string{"exitCode": "0"}), now); len(got) != 0 {
		t.Errorf("a clean exit: %+v", got)
	}
	// OOM is reported once, the die that follows is not.
	if got := w.process(ev("oom", "d", nil), now); len(got) != 1 || got[0].Name != "container.oom" {
		t.Errorf("oom: %+v", got)
	}
	if got := w.process(ev("die", "d", map[string]string{"exitCode": "137"}), now.Add(time.Second)); len(got) != 0 {
		t.Errorf("die after oom: %+v", got)
	}
	if got := w.process(ev("health_status: unhealthy", "e", nil), now); len(got) != 1 || got[0].Name != "container.unhealthy" {
		t.Errorf("unhealthy: %+v", got)
	}
}

func TestWatcherHealthy(t *testing.T) {
	w := newWatcher(nil)
	now := time.Date(2026, 11, 7, 9, 0, 0, 0, time.UTC)
	// Healthy without an unhealthy before it: every start, not news.
	if got := w.process(ev("health_status: healthy", "a", nil), now); len(got) != 0 {
		t.Fatalf("healthy without a problem: %+v", got)
	}
	bad := w.process(ev("health_status: unhealthy", "a", nil), now)
	if len(bad) != 1 || bad[0].Subject != "web-1" {
		t.Fatalf("unhealthy: %+v", bad)
	}
	got := w.process(ev("health_status: healthy", "a", nil), now.Add(time.Minute))
	if len(got) != 1 || got[0].Name != "container.healthy" || got[0].Severity != "info" ||
		got[0].Stack != bad[0].Stack || got[0].Subject != bad[0].Subject {
		t.Fatalf("healthy: %+v", got)
	}
	// Once per problem.
	if got := w.process(ev("health_status: healthy", "a", nil), now.Add(2*time.Minute)); len(got) != 0 {
		t.Errorf("healthy twice: %+v", got)
	}
	// An unhealthy the quiet period holds back has no recovery either.
	if got := w.process(ev("health_status: unhealthy", "a", nil), now.Add(3*time.Minute)); len(got) != 0 {
		t.Errorf("unhealthy within the quiet period: %+v", got)
	}
	if got := w.process(ev("health_status: healthy", "a", nil), now.Add(4*time.Minute)); len(got) != 0 {
		t.Errorf("healthy after a held-back unhealthy: %+v", got)
	}
	// A reported unhealthy, then the quiet period's repeats: the recovery still goes out.
	w.process(ev("health_status: unhealthy", "a", nil), now.Add(31*time.Minute))
	w.process(ev("health_status: unhealthy", "a", nil), now.Add(32*time.Minute))
	if got := w.process(ev("health_status: healthy", "a", nil), now.Add(33*time.Minute)); len(got) != 1 {
		t.Errorf("healthy after repeats: %+v", got)
	}
	// A removed container's problem is forgotten.
	w.process(ev("health_status: unhealthy", "b", nil), now)
	w.process(ev("destroy", "b", nil), now)
	if got := w.process(ev("health_status: healthy", "b", nil), now); len(got) != 0 {
		t.Errorf("healthy after destroy: %+v", got)
	}
}

func TestWatcherRecovered(t *testing.T) {
	w := newWatcher(nil)
	now := time.Date(2026, 11, 7, 9, 0, 0, 0, time.UTC)
	// Running for a long time without a crash: nothing to recover from.
	w.process(ev("start", "a", nil), now)
	if got := w.tick(now.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("recovered without a crash: %+v", got)
	}
	crash := w.process(ev("die", "a", map[string]string{"exitCode": "1"}), now)
	if len(crash) != 1 {
		t.Fatalf("crash: %+v", crash)
	}
	// Dead: no recovery however long it stays down.
	if got := w.tick(now.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("recovered while down: %+v", got)
	}
	w.process(ev("start", "a", nil), now.Add(time.Minute))
	// Crashing again before ten minutes resets the clock, even when it isn't reported.
	w.process(ev("die", "a", map[string]string{"exitCode": "1"}), now.Add(5*time.Minute))
	w.process(ev("start", "a", nil), now.Add(6*time.Minute))
	if got := w.tick(now.Add(15 * time.Minute)); len(got) != 0 {
		t.Fatalf("recovered too early: %+v", got)
	}
	got := w.tick(now.Add(16 * time.Minute))
	if len(got) != 1 || got[0].Name != "container.recovered" || got[0].Severity != "info" ||
		got[0].Stack != crash[0].Stack || got[0].Subject != crash[0].Subject {
		t.Fatalf("recovered: %+v", got)
	}
	if got := w.tick(now.Add(time.Hour)); len(got) != 0 {
		t.Errorf("recovered twice: %+v", got)
	}
	// A crash loop and an OOM kill recover the same way.
	for i := range 3 {
		w.process(ev("die", "b", map[string]string{"exitCode": "1"}), now.Add(time.Duration(i)*time.Minute))
	}
	w.process(ev("start", "b", nil), now.Add(3*time.Minute))
	if got := w.tick(now.Add(13 * time.Minute)); len(got) != 1 || got[0].Name != "container.recovered" {
		t.Errorf("after a crash loop: %+v", got)
	}
	w.process(ev("oom", "c", nil), now)
	w.process(ev("die", "c", map[string]string{"exitCode": "137"}), now)
	w.process(ev("start", "c", nil), now)
	if got := w.tick(now.Add(10 * time.Minute)); len(got) != 1 || got[0].Name != "container.recovered" {
		t.Errorf("after an OOM kill: %+v", got)
	}
	// A stop on purpose after a crash, then a start: it recovers once running.
	w.process(ev("die", "d", map[string]string{"exitCode": "1"}), now)
	w.process(ev("kill", "d", nil), now.Add(time.Minute))
	w.process(ev("die", "d", map[string]string{"exitCode": "137"}), now.Add(time.Minute))
	if got := w.tick(now.Add(time.Hour)); len(got) != 0 {
		t.Errorf("recovered while stopped: %+v", got)
	}
}
