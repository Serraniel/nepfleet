// SPDX-License-Identifier: AGPL-3.0-or-later

package fleet

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Task is a command NepFleet runs in one of a stack's services on a
// schedule, such as a nightly cleanup (docs/tasks.md).
type Task struct {
	Name    string `yaml:"name" schema:"required"`
	Service string `yaml:"service" schema:"required"`
	// Command runs as it is, without a shell: ["php", "occ", "files:scan", "--all"].
	// For a shell, say so: ["sh", "-c", "…"].
	Command []string `yaml:"command" schema:"required"`
	// At runs it daily at this time ("03:00"), on Days when given.
	At   string   `yaml:"at"`
	Days []string `yaml:"days"`
	// Every runs it this long after the last run ("6h"), instead of At.
	Every string `yaml:"every"`
	// Timezone of At, an IANA name; empty means the host's.
	Timezone string `yaml:"timezone"`
	// Timeout stops a run that takes longer ("1h" by default).
	Timeout string `yaml:"timeout"`
}

var (
	taskNameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,62})$`)
	// serviceNameRe: what Compose allows for a service's name.
	serviceNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
)

var weekdays = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

// minEvery keeps a task from running all the time.
const minEvery = 5 * time.Minute

// DefaultTaskTimeout is a task's Timeout when it sets none.
const DefaultTaskTimeout = time.Hour

func checkTasks(ts []Task, mode string) error {
	if len(ts) > 0 && mode == "swarm" {
		return fmt.Errorf("spec.tasks: only compose stacks have tasks for now")
	}
	seen := map[string]bool{}
	for i, t := range ts {
		at := fmt.Sprintf("spec.tasks[%d]", i)
		switch {
		case !taskNameRe.MatchString(t.Name):
			return fmt.Errorf("%s.name: %q must be lowercase letters, digits and dashes", at, t.Name)
		case seen[t.Name]:
			return fmt.Errorf("%s.name: %q is there twice", at, t.Name)
		case !serviceNameRe.MatchString(t.Service):
			return fmt.Errorf("%s.service: %q is not a service name", at, t.Service)
		case len(t.Command) == 0 || t.Command[0] == "":
			return fmt.Errorf("%s.command: a command is required, as a list: [program, arguments…]", at)
		case (t.At == "") == (t.Every == ""):
			return fmt.Errorf("%s: set either at (a time of day) or every (a duration)", at)
		}
		seen[t.Name] = true
		if _, err := t.Location(); err != nil {
			return fmt.Errorf("%s.timezone: %q is unknown", at, t.Timezone)
		}
		if t.At != "" {
			if _, err := time.Parse("15:04", t.At); err != nil {
				return fmt.Errorf("%s.at: %q is not a time like 03:00", at, t.At)
			}
		} else {
			if len(t.Days) > 0 {
				return fmt.Errorf("%s.days: only with at", at)
			}
			if d, err := time.ParseDuration(t.Every); err != nil || d < minEvery {
				return fmt.Errorf("%s.every: %q is not a duration of at least 5m, like 6h", at, t.Every)
			}
		}
		for _, d := range t.Days {
			if _, ok := weekdays[strings.ToLower(d)]; !ok {
				return fmt.Errorf("%s.days: %q is not one of mon, tue, wed, thu, fri, sat, sun", at, d)
			}
		}
		if t.Timeout != "" {
			if d, err := time.ParseDuration(t.Timeout); err != nil || d <= 0 {
				return fmt.Errorf("%s.timeout: %q is not a duration like 30m", at, t.Timeout)
			}
		}
	}
	return nil
}

// Location is the time zone At is in.
func (t Task) Location() (*time.Location, error) {
	if t.Timezone == "" {
		return time.Local, nil
	}
	return time.LoadLocation(t.Timezone)
}

// TimeoutOr is how long a run may take.
func (t Task) TimeoutOr() time.Duration {
	if d, err := time.ParseDuration(t.Timeout); err == nil && d > 0 {
		return d
	}
	return DefaultTaskTimeout
}

// Next is when the task runs next after after: the next At on one of its
// days, or after plus Every. A checked task always has one.
func (t Task) Next(after time.Time) time.Time {
	if t.Every != "" {
		d, err := time.ParseDuration(t.Every)
		if err != nil || d < minEvery {
			d = minEvery
		}
		return after.Add(d)
	}
	loc, err := t.Location()
	if err != nil {
		loc = time.Local
	}
	hm, err := time.Parse("15:04", t.At)
	if err != nil {
		return time.Time{}
	}
	a := after.In(loc)
	for i := 0; i <= 7; i++ {
		day := a.AddDate(0, 0, i)
		at := time.Date(day.Year(), day.Month(), day.Day(), hm.Hour(), hm.Minute(), 0, 0, loc)
		if !at.After(after) || !t.onDay(at.Weekday()) {
			continue
		}
		return at
	}
	return time.Time{}
}

func (t Task) onDay(d time.Weekday) bool {
	if len(t.Days) == 0 {
		return true
	}
	return slices.ContainsFunc(t.Days, func(s string) bool { return weekdays[strings.ToLower(s)] == d })
}

// Schedule says when the task runs, for people.
func (t Task) Schedule() string {
	if t.Every != "" {
		return "every " + t.Every
	}
	s := "daily at " + t.At
	if len(t.Days) > 0 {
		s = "at " + t.At + " on " + strings.Join(t.Days, ", ")
	}
	if t.Timezone != "" {
		s += " (" + t.Timezone + ")"
	}
	return s
}
