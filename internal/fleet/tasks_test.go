// SPDX-License-Identifier: AGPL-3.0-or-later

package fleet

import (
	"strings"
	"testing"
	"time"
)

func TestTaskNext(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no time zone data")
	}
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, berlin)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	daily := Task{At: "03:00", Timezone: "Europe/Berlin"}
	for _, c := range []struct {
		task        Task
		after, want string
	}{
		{daily, "2026-12-27 02:59", "2026-12-27 03:00"},
		{daily, "2026-12-27 03:00", "2026-12-28 03:00"}, // not the same run again
		{daily, "2026-12-27 10:00", "2026-12-28 03:00"},
		// Mondays only: 2026-12-27 is a Sunday.
		{Task{At: "03:00", Days: []string{"mon"}, Timezone: "Europe/Berlin"}, "2026-12-27 10:00", "2026-12-28 03:00"},
		{Task{At: "03:00", Days: []string{"Sun"}, Timezone: "Europe/Berlin"}, "2026-12-27 10:00", "2027-01-03 03:00"},
		{Task{Every: "6h"}, "2026-12-27 10:00", "2026-12-27 16:00"},
		// Into summer time: 03:00 still comes, an hour less after the last one.
		{daily, "2027-03-27 03:00", "2027-03-28 03:00"},
	} {
		if got := c.task.Next(at(c.after)); !got.Equal(at(c.want)) {
			t.Errorf("%s after %s: %s, want %s", c.task.Schedule(), c.after, got.In(berlin), c.want)
		}
	}
}

func TestCheckTasks(t *testing.T) {
	ok := Task{Name: "scan", Service: "app", Command: []string{"php", "occ", "files:scan"}, At: "03:00"}
	if err := checkTasks([]Task{ok, {Name: "clean", Service: "app", Command: []string{"true"}, Every: "6h", Timeout: "10m"}}, "compose"); err != nil {
		t.Fatal(err)
	}
	for want, ts := range map[string][]Task{
		"only compose": {ok},
		"twice":        {ok, ok},
		"either at":    {{Name: "x", Service: "app", Command: []string{"true"}}},
		"at least 5m":  {{Name: "x", Service: "app", Command: []string{"true"}, Every: "1m"}},
		"03:00":        {{Name: "x", Service: "app", Command: []string{"true"}, At: "3am"}},
		"only with at": {{Name: "x", Service: "app", Command: []string{"true"}, Every: "1h", Days: []string{"mon"}}},
		"one of mon":   {{Name: "x", Service: "app", Command: []string{"true"}, At: "03:00", Days: []string{"monday"}}},
		"a command":    {{Name: "x", Service: "app", At: "03:00"}},
		"unknown":      {{Name: "x", Service: "app", Command: []string{"true"}, At: "03:00", Timezone: "Mars/Olympus"}},
		"lowercase":    {{Name: "Scan", Service: "app", Command: []string{"true"}, At: "03:00"}},
	} {
		mode := "compose"
		if want == "only compose" {
			mode = "swarm"
		}
		if err := checkTasks(ts, mode); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
