// SPDX-License-Identifier: AGPL-3.0-or-later

package deploy

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Serraniel/nepfleet/internal/render"
)

// verifyRunner answers docker's read commands by the start of the call.
type verifyRunner struct {
	t       *testing.T
	answers map[string]string
}

func (v *verifyRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	call := strings.Join(args, " ")
	if args[0] == "compose" {
		call = call[strings.Index(call, "config "):]
	}
	for prefix, answer := range v.answers {
		if strings.HasPrefix(call, prefix) {
			return []byte(answer), nil
		}
	}
	v.t.Errorf("unexpected docker %s", call)
	return nil, fmt.Errorf("unexpected docker %s", call)
}

const (
	digestA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

	verifyConfig = `name: app
services:
  setup:
    image: app:1
    restart: "no"
    networks: {default: null}
  web:
    image: app:1
    environment:
      PASSWORD: pa$$word
      FROM_HOST: null
    labels: {caddy: app.example.org}
    networks: {default: null, ingress: null}
    ports:
      - {mode: ingress, target: 80, published: "8080", protocol: tcp}
    volumes:
      - {type: volume, source: data, target: /data}
      - {type: bind, source: /srv/conf, target: /conf}
networks:
  default: {name: app_default}
  ingress: {name: nepfleet_ingress, external: true}
volumes:
  data: {name: app_data}
`
	webContainer = `{"Image": "sha256:1", "RestartCount": 0,
 "State": {"Status": "running", "ExitCode": 0, "Health": {"Status": "healthy"}},
 "Config": {"Env": ["PASSWORD=pa$word", "PATH=/bin"], "Labels": {"com.docker.compose.service": "web", "com.docker.compose.config-hash": "h1", "caddy": "app.example.org", "maintainer": "x"}},
 "HostConfig": {"PortBindings": {"80/tcp": [{"HostIp": "", "HostPort": "8080"}]}},
 "Mounts": [{"Type": "volume", "Name": "app_data", "Destination": "/data"}, {"Type": "bind", "Destination": "/conf"}],
 "NetworkSettings": {"Networks": {"app_default": {}, "nepfleet_ingress": {}}}}`
	setupContainer = `{"Image": "sha256:1", "State": {"Status": "exited", "ExitCode": 0},
 "Config": {"Labels": {"com.docker.compose.service": "setup", "com.docker.compose.config-hash": "h2"}},
 "NetworkSettings": {"Networks": {"app_default": {}}}}`
	runContainer = `{"State": {"Status": "exited", "ExitCode": 1}, "Config": {"Labels": {"com.docker.compose.service": "web", "com.docker.compose.oneoff": "True"}}}`
)

func verifyFindings(t *testing.T, mode string, answers map[string]string, pins map[string]string) []string {
	t.Helper()
	out := &render.Output{Files: map[string][]byte{render.ComposeFile: []byte("services: {}\n"), render.EnvFile: nil}}
	found, labels, err := Verify(context.Background(), &verifyRunner{t, answers}, "app", mode, t.TempDir(), out, pins, VerifyOptions{MaxRestarts: 5})
	if err != nil {
		t.Fatal(err)
	}
	if labels["web"]["caddy"] != "app.example.org" {
		t.Errorf("labels of web: %v", labels["web"])
	}
	var got []string
	for _, f := range found {
		got = append(got, f.Service+" "+f.Kind+": "+f.Detail)
		if strings.Contains(f.Detail, "pa$") {
			t.Errorf("a finding shows a secret: %s", f.Detail)
		}
	}
	return got
}

func TestVerifyCompose(t *testing.T) {
	replace := func(s, old, with string) string {
		t.Helper()
		if !strings.Contains(s, old) {
			t.Fatalf("%q not in the fixture", old)
		}
		return strings.Replace(s, old, with, 1)
	}
	for name, tc := range map[string]struct {
		containers []string
		digests    string
		want       []string
	}{
		"as the repository says": {containers: []string{webContainer, setupContainer, runContainer}},
		"a pruned one-shot":      {containers: []string{webContainer}},
		"nothing runs":           {want: []string{" missing: no containers: the stack isn't running on this host"}},
		"a service is gone":      {containers: []string{setupContainer}, want: []string{"web missing: no container"}},
		"too many containers":    {containers: []string{webContainer, webContainer}, want: []string{"web config: 2 containers instead of 1"}},
		"an unknown service": {containers: []string{webContainer, replace(webContainer, `service": "web"`, `service": "old"`)},
			want: []string{"old extra: a container of a service the repository doesn't have"}},
		"another image": {containers: []string{webContainer}, digests: `["app@sha256:bbb"]`,
			want: []string{"web image: app:1 doesn't run the digest lock.yaml pins (sha256:aaaaaaaaaaaa)"}},
		"one of several digests": {containers: []string{webContainer}, digests: `["app@sha256:bbb","app@` + digestA + `"]`},
		"environment": {containers: []string{replace(webContainer, "PASSWORD=pa$word", "PASSWORD=pa$old")},
			want: []string{"web config: environment differs: PASSWORD"}},
		"label": {containers: []string{replace(webContainer, `"caddy": "app.example.org"`, `"caddy": "old.example.org"`)},
			want: []string{"web config: labels differ: caddy"}},
		"a lost and an added network": {containers: []string{replace(webContainer, `"nepfleet_ingress": {}`, `"other": {}`)},
			want: []string{"web config: not on network nepfleet_ingress", "web config: also on network other"}},
		"volumes": {containers: []string{replace(replace(webContainer, `"Name": "app_data"`, `"Name": "old_data"`), `"/conf"`, `"/etc"`)},
			want: []string{"web config: nothing mounted at /conf", "web config: another volume than app_data at /data"}},
		"port": {containers: []string{replace(webContainer, `"HostPort": "8080"`, `"HostPort": "8081"`)},
			want: []string{"web config: port 8080 isn't published to 80/tcp"}},
		"a setting only the hash covers": {containers: []string{replace(webContainer, `"h1"`, `"h0"`)},
			want: []string{"web config: made from other settings than the repository's, so compose would recreate it"}},
		"unhealthy": {containers: []string{replace(webContainer, `"healthy"`, `"unhealthy"`)}, want: []string{"web health: unhealthy"}},
		"stopped":   {containers: []string{replace(webContainer, `"running", "ExitCode": 0`, `"exited", "ExitCode": 137`)}, want: []string{"web health: exited with code 137"}},
		"restarts":  {containers: []string{replace(webContainer, `"RestartCount": 0`, `"RestartCount": 6`)}, want: []string{"web health: restarted 6 times"}},
		"a failed one-shot": {containers: []string{webContainer, replace(setupContainer, `"ExitCode": 0`, `"ExitCode": 3`)},
			want: []string{"setup health: exited with code 3"}},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.digests == "" {
				tc.digests = `["app@` + digestA + `"]`
			}
			got := verifyFindings(t, "compose", map[string]string{
				"config --format": verifyConfig,
				"config --hash":   "web h1\nsetup h2\n",
				"ps ":             strings.Repeat("id\n", len(tc.containers)),
				"inspect ":        "[" + strings.Join(tc.containers, ",") + "]",
				"image inspect":   tc.digests,
			}, map[string]string{"app:1": digestA})
			if !slices.Equal(got, tc.want) {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestVerifySwarm(t *testing.T) {
	const service = `{"Spec": {"Name": "app_web", "Labels": {"caddy": "app.example.org", "com.docker.stack.namespace": "app"},
 "TaskTemplate": {"ContainerSpec": {"Image": "app:1@` + digestA + `", "Env": ["PASSWORD=pa$word"],
   "Mounts": [{"Type": "volume", "Source": "app_data", "Target": "/data"}, {"Type": "bind", "Source": "/srv/conf", "Target": "/conf"}]},
  "Networks": [{"Target": "n1"}, {"Target": "n2"}]},
 "EndpointSpec": {"Ports": [{"Protocol": "tcp", "TargetPort": 80, "PublishedPort": 8080}]}}}`
	const setup = `{"Spec": {"Name": "app_setup", "TaskTemplate": {"ContainerSpec": {"Image": "app:1@` + digestA + `"}, "Networks": [{"Target": "n1"}]}}}`
	for name, tc := range map[string]struct {
		service, ls string
		want        []string
	}{
		"as the repository says": {service: service},
		"label":                  {service: strings.Replace(service, "app.example.org", "old.example.org", 1), want: []string{"web config: service labels differ: caddy"}},
		"image": {service: strings.Replace(service, digestA, "sha256:bbb", 1),
			want: []string{"web image: runs app:1@sha256:bbb instead of app:1@sha256:aaaaaaaaaaaa"}},
		"network": {service: strings.Replace(service, `, {"Target": "n2"}`, "", 1), want: []string{"web config: not on network nepfleet_ingress"}},
		"too few replicas and an unfinished job": {service: service, ls: "app_web\t0/1\napp_setup\t1/1 (0/1 completed)\n",
			want: []string{"setup health: 0 of 1 runs completed", "web health: 0 of 1 replicas run"}},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.ls == "" {
				tc.ls = "app_web\t1/1\napp_setup\t0/1 (1/1 completed)\n"
			}
			got := verifyFindings(t, "swarm", map[string]string{
				"config --format": verifyConfig,
				"service ls":      tc.ls,
				"service inspect": "[" + tc.service + "," + setup + "]",
				"network ls":      "n1\tapp_default\nn2\tnepfleet_ingress\n",
			}, map[string]string{"app:1": digestA})
			if !slices.Equal(got, tc.want) {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
	got := verifyFindings(t, "swarm", map[string]string{"config --format": verifyConfig, "service ls": ""}, nil)
	if want := []string{" missing: no services: the stack isn't deployed on this swarm"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestStrays(t *testing.T) {
	r := &verifyRunner{t, map[string]string{"ps ": "kept\t/state/stacks/kept\ngone\t/state/stacks/gone\ngone\t/state/stacks/gone\nforeign\t/home/me/foreign\n"}}
	got, err := Strays(context.Background(), r, "/state", map[string]bool{"kept": true})
	if err != nil || !slices.Equal(got, []string{"gone"}) {
		t.Errorf("got %q, %v", got, err)
	}
}
