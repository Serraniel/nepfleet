// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Serraniel/neptide/pkg/kuma"

	"github.com/Serraniel/nepfleet/internal/deploy"
	"github.com/Serraniel/nepfleet/internal/fleet"
)

func TestIntegrationLabels(t *testing.T) {
	for name, tc := range map[string]struct {
		wants  func(map[string]string) []string
		labels map[string]string
		want   []string
	}{
		"caddy": {caddyHosts, map[string]string{
			"caddy":               "a.example.org, https://B.example.org:8443/path",
			"caddy_1":             "c.example.org",
			"caddy_2":             "(snippet)",
			"caddy_3":             ":8080",
			"caddy.reverse_proxy": "{{upstreams 80}}",
			"caddyfile":           "no",
		}, []string{"a.example.org", "b.example.org", "c.example.org"}},
		"homepage":                 {homepageTiles, map[string]string{"homepage.group": "Apps", "homepage.name": "App"}, []string{"App"}},
		"homepage without a group": {homepageTiles, map[string]string{"homepage.name": "App"}, nil},
		"kuma": {kumaMonitors, map[string]string{
			"kuma.app.http.name":                   "App",
			"kuma.app.http.url":                    "https://a.example.org",
			"kuma.app-db.docker.name":              "Database",
			"kuma.host.docker_host.name":           "Docker",
			"kuma.nepfleet.notification.name":      "NepFleet",
			"kuma.nepfleet.notification.is_active": "true",
		}, []string{"App", "Database"}},
	} {
		got := tc.wants(tc.labels)
		slices.Sort(got)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

type execRunner map[string]string // URL → answer

func (x execRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	if args[0] == "ps" {
		return []byte("id1\n"), nil
	}
	if a, ok := x[args[len(args)-1]]; ok {
		return []byte(a), nil
	}
	return nil, errors.New("docker exec: wget: can't connect")
}

func TestAskCaddyAndHomepage(t *testing.T) {
	s := &fleet.Stack{}
	s.Metadata.Name = "caddy"
	r := execRunner{
		"http://127.0.0.1:2019/config/":      `{"apps":{"http":{"servers":{"srv0":{"routes":[{"match":[{"host":["a.example.org"]}],"handle":[{"routes":[{"match":[{"host":["b.example.org"]}]}]}]}]}}}}}`,
		"http://127.0.0.1:3000/api/services": `[{"name":"Apps","services":[{"name":"App"}],"groups":[{"name":"Inner","services":[{"name":"Nested"}]}]}]`,
	}
	has, err := askCaddy(context.Background(), nil, r, s)
	_, a := has["a.example.org"]
	_, b := has["b.example.org"]
	if err != nil || len(has) != 2 || !a || !b {
		t.Errorf("caddy: %v, %v", has, err)
	}
	has, err = askHomepage(context.Background(), nil, r, s)
	_, app := has["App"]
	_, nested := has["Nested"]
	if err != nil || len(has) != 2 || !app || !nested {
		t.Errorf("homepage: %v, %v", has, err)
	}
	if _, err = askCaddy(context.Background(), nil, execRunner{}, s); err == nil || !strings.Contains(err.Error(), "can't connect") {
		t.Errorf("a Caddy that doesn't answer: %v", err)
	}
}

// An integration that is slow once, as on a host under load, is asked again;
// one that never answers says so, instead of "signal: killed".
func TestAskIntegrationWaits(t *testing.T) {
	setForTest(t, &integrationWait, 20*time.Millisecond)
	s := &fleet.Stack{}
	calls := 0
	slowOnce := integration{has: func(ctx context.Context, _ *env, _ deploy.Runner, _ *fleet.Stack) (map[string]known, error) {
		calls++
		if calls == 1 {
			<-ctx.Done()
			return nil, errors.New("docker exec id1 wget: signal: killed")
		}
		return map[string]known{"a.example.org": {}}, nil
	}}
	if has, err := askIntegration(context.Background(), slowOnce, nil, nil, s); err != nil || len(has) != 1 || calls != 2 {
		t.Errorf("slow once: %v, %v after %d calls", has, err, calls)
	}
	calls = 0
	never := integration{has: func(ctx context.Context, _ *env, _ deploy.Runner, _ *fleet.Stack) (map[string]known, error) {
		calls++
		<-ctx.Done()
		return nil, errors.New("docker exec id1 wget: signal: killed")
	}}
	_, err := askIntegration(context.Background(), never, nil, nil, s)
	if err == nil || !strings.Contains(err.Error(), "didn't answer within 20ms, twice") || calls != 2 {
		t.Errorf("never answers: %v after %d calls", err, calls)
	}
	calls = 0
	refuses := integration{has: func(context.Context, *env, deploy.Runner, *fleet.Stack) (map[string]known, error) {
		calls++
		return nil, errors.New("docker exec: wget: can't connect")
	}}
	if _, err := askIntegration(context.Background(), refuses, nil, nil, s); err == nil || !strings.Contains(err.Error(), "can't connect") || calls != 1 {
		t.Errorf("an error that isn't a timeout isn't retried: %v after %d calls", err, calls)
	}
}

func TestOnStatusPage(t *testing.T) {
	var monitors []kuma.Monitor
	if err := json.Unmarshal([]byte(`[
		{"id": 1, "name": "App", "tags": [{"name": "nepfleet-id", "value": "h/app/app"}]},
		{"id": 2, "name": "New", "tags": [{"name": "nepfleet-id", "value": "h/new/new"}]},
		{"id": 3, "name": "Mine"}]`), &monitors); err != nil {
		t.Fatal(err)
	}
	has := onStatusPage(monitors, "status", []int{1}, map[int]string{1: "timeout"})
	if n, ok := has["New"]; has["App"].unlisted || !ok || !n.unlisted || has["Mine"].unlisted {
		t.Errorf("with a page: %v", has)
	}
	if has["App"].down != "timeout" || has["Mine"].down != "" {
		t.Errorf("down: %v", has)
	}
	if has := onStatusPage(monitors, "", nil, nil); has["New"].unlisted {
		t.Errorf("without a page nothing is missing from it: %v", has)
	}
	if g := kumaGroups(map[string]string{"kuma.all.group.name": "All", "kuma.app.http.name": "App"}); !slices.Equal(g, []string{"All"}) {
		t.Errorf("groups: %q", g)
	}
}

func TestKumaDown(t *testing.T) {
	// The shape of /api/status-page/heartbeat/<slug>, newest last, from a
	// real Uptime Kuma 2.
	beats := func(statuses ...int) string {
		var b []string
		for i, s := range statuses {
			b = append(b, fmt.Sprintf(`{"status":%d,"time":"2026-12-27 04:%02d:00.000","msg":"m%d"}`, s, i, i))
		}
		return "[" + strings.Join(b, ",") + "]"
	}
	body := `{"heartbeatList":{` +
		`"1":` + beats(1, 0, 0, 0, 0, 0) + `,` + // down for its last five
		`"2":` + beats(0, 0, 0, 0, 1) + `,` + // back up
		`"3":` + beats(0, 0, 0) + `,` + // too few to tell
		`"4":` + beats(0, 0, 2, 0, 0) + `,` + // pending in between
		`"5":` + strings.Replace(beats(0, 0, 0, 0, 0), `"msg":"m4"`, `"msg":""`, 1) + // no message
		`},"uptimeList":{}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/status-page/heartbeat/status":
			_, _ = io.WriteString(w, body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 27, 4, 7, 0, 0, time.UTC)
	down, err := kumaDown(context.Background(), srv.URL+"/", "status", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(down) != 2 || down[1] != "m5" || !strings.Contains(down[5], "see the monitor") {
		t.Errorf("%v", down)
	}
	if down, err := kumaDown(context.Background(), srv.URL, "gone", now); err != nil || down != nil {
		t.Errorf("no page: %v %v", down, err)
	}
	// Paused since: a minute apart, the last a day ago, so no finding.
	if down, err := kumaDown(context.Background(), srv.URL, "status", now.Add(24*time.Hour)); err != nil || len(down) != 0 {
		t.Errorf("paused: %v %v", down, err)
	}
	// From the target: one line, no escapes, cut short.
	if m := kumaMsg("bad\x1b[31m\r\nline " + strings.Repeat("x", 300)); strings.ContainsAny(m, "\x1b\r\n") || len([]rune(m)) != 201 || !strings.HasPrefix(m, "bad [31m line x") {
		t.Errorf("msg: %q", m)
	}

	// Newest last after sorting, whatever order Kuma sends them in.
	shuffled := map[string][]kumaBeat{"7": {
		{Status: 0, Time: "2026-12-27 04:05:00.000"}, {Status: 1, Time: "2026-12-27 04:06:00.000"},
		{Status: 0, Time: "2026-12-27 04:01:00.000"}, {Status: 0, Time: "2026-12-27 04:02:00.000"},
		{Status: 0, Time: "2026-12-27 04:03:00.000"}, {Status: 0, Time: "2026-12-27 04:04:00.000"}}}
	if d := downMonitors(shuffled, now); len(d) != 0 {
		t.Errorf("up last: %v", d)
	}
}
