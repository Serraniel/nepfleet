// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/deploy"
	"github.com/Serraniel/nepfleet/internal/doctor"
)

// routeOut answers ip -6 route get with out, or fails with err.
type routeOut struct {
	out string
	err error
}

func (r routeOut) Run(context.Context, string, ...string) ([]byte, error) {
	return []byte(r.out), r.err
}

func TestHostIPv6(t *testing.T) {
	for _, c := range []struct {
		out  string
		err  error
		want string
	}{
		{out: "2001:4860:4860::8888 from :: via fe80::1 dev ens3 proto ra src 2a03:4000:40:b45::1 metric 1024 pref medium\n", want: "2a03:4000:40:b45::1"},
		// Only a ULA or link-local source: nothing public.
		{out: "2001:4860:4860::8888 from :: via fd00::1 dev eth0 src fd00::2 metric 1024\n", want: ""},
		{err: errors.New("docker run: exit status 2: RTNETLINK answers: Network is unreachable"), want: ""},
	} {
		got, err := hostIPv6(context.Background(), routeOut{c.out, c.err}, "img")
		if err != nil || got != c.want {
			t.Errorf("%q %v: %q %v, want %q", c.out, c.err, got, err, c.want)
		}
	}
	if _, err := hostIPv6(context.Background(), routeOut{err: errors.New("no such image")}, "img"); err == nil {
		t.Error("another failure isn't 'no IPv6'")
	}
}

// The fix gives a running ingress network IPv6 and keeps its containers on
// it, with their aliases; again, it has nothing to do.
func TestFixIngressIPv6(t *testing.T) {
	if exec.Command("docker", "info").Run() != nil {
		t.Skip("no Docker")
	}
	ctx := context.Background()
	r := deploy.Docker{}
	name := fmt.Sprintf("nepfleet-v6test-%d", time.Now().UnixNano())
	box := name + "-web"
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-fv", box).Run()
		_ = exec.Command("docker", "network", "rm", name).Run()
	})
	if _, err := r.Run(ctx, "", "network", "create", "--label", "test=nepfleet", name); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(ctx, "", "run", "-d", "--name", box, "--network", name, "--network-alias", "web", "nginx:1.29-alpine"); err != nil {
		t.Fatal(err)
	}
	c, _ := newStackFleet(t)
	e, err := c.open()
	if err != nil {
		t.Fatal(err)
	}
	e.fleet.Spec.IngressNetwork = name
	if ch, ok := ipv6Check(ctx, r, e); ok {
		t.Errorf("no Caddy here, nothing to say: %+v", ch)
	}

	var out bytes.Buffer
	if err := fixIngressIPv6(ctx, r, e, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	n, err := inspectIngress(ctx, r, name)
	if err != nil {
		t.Fatal(err)
	}
	if !n.EnableIPv6 || n.Labels["test"] != "nepfleet" || len(n.Containers) != 1 {
		t.Fatalf("after the fix: %+v\n%s", n, out.String())
	}
	aliases, err := r.Run(ctx, "", "inspect", box, "--format", "{{json (index .NetworkSettings.Networks \""+name+"\").Aliases}}")
	if err != nil || !strings.Contains(string(aliases), `"web"`) {
		t.Errorf("aliases: %s %v", aliases, err)
	}
	if ch, ok := ipv6Check(ctx, r, e); !ok || ch.Status != doctor.OK {
		t.Errorf("check after the fix: %+v %v", ch, ok)
	}
	out.Reset()
	if err := fixIngressIPv6(ctx, r, e, &out); err != nil || !strings.Contains(out.String(), "has IPv6 already") {
		t.Errorf("again: %v %s", err, out.String())
	}
}
