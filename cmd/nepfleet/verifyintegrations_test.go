// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Serraniel/neptide/pkg/kuma"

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
	if err != nil || len(has) != 2 || !has["a.example.org"] || !has["b.example.org"] {
		t.Errorf("caddy: %v, %v", has, err)
	}
	has, err = askHomepage(context.Background(), nil, r, s)
	if err != nil || len(has) != 2 || !has["App"] || !has["Nested"] {
		t.Errorf("homepage: %v, %v", has, err)
	}
	if _, err = askCaddy(context.Background(), nil, execRunner{}, s); err == nil || !strings.Contains(err.Error(), "can't connect") {
		t.Errorf("a Caddy that doesn't answer: %v", err)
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
	has := onStatusPage(monitors, "status", []int{1})
	if listed, known := has["New"]; !has["App"] || !known || listed || !has["Mine"] {
		t.Errorf("with a page: %v", has)
	}
	if has := onStatusPage(monitors, "", nil); !has["New"] {
		t.Errorf("without a page nothing is missing from it: %v", has)
	}
	if g := kumaGroups(map[string]string{"kuma.all.group.name": "All", "kuma.app.http.name": "App"}); !slices.Equal(g, []string{"All"}) {
		t.Errorf("groups: %q", g)
	}
}
