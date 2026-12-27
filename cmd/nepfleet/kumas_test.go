// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/fleet"
)

// An Uptime Kuma stack counts as the fleet's Kuma, without fleet.yaml naming it.
func TestKumasFromStacks(t *testing.T) {
	dir := t.TempDir()
	if err := fleet.Init(dir); err != nil {
		t.Fatal(err)
	}
	stack := func(name, spec string) {
		d := filepath.Join(dir, "stacks", name)
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
		y := "apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: " + name + "}\nspec:\n" + spec
		if err := os.WriteFile(filepath.Join(d, "stack.yaml"), []byte(y), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stack("status", "  target: local\n  template: {source: main, name: uptime-kuma}\n  values:\n    KUMA_USERNAME: ops\n")
	stack("elsewhere", "  target: other\n  template: {source: main, name: uptime-kuma}\n")
	e, err := common{fleetDir: dir, stateDir: t.TempDir(), host: "h", offline: true}.open()
	if err != nil {
		t.Fatal(err)
	}
	kumas, err := e.kumas()
	if err != nil || len(kumas) != 1 {
		t.Fatalf("%+v %v", kumas, err)
	}
	k := kumas[0]
	// No such container runs here, so it stays by name.
	if k.Name != "status" || k.URL != "http://status-uptime-kuma-1:3001" || k.Username != "ops" || k.RollingUpdates != "incident" {
		t.Errorf("%+v", k.KumaInstance)
	}
}

func TestReachable(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	// 127.0.0.2 has nothing on that port; 127.0.0.1 does.
	if got := reachable([]string{"127.0.0.2", "127.0.0.1"}, port, time.Second); got != "127.0.0.1" {
		t.Errorf("reachable = %q", got)
	}
	if got := reachable([]string{"127.0.0.2"}, port, time.Second); got != "" {
		t.Errorf("nothing listening: %q", got)
	}
}

// On a host with an uptime-kuma stack running, NepFleet not in a container:
// NEPFLEET_TEST_KUMA_CONTAINER names its container (uptime-kuma-uptime-kuma-1).
func TestStackKumaURLOnHost(t *testing.T) {
	c := os.Getenv("NEPFLEET_TEST_KUMA_CONTAINER")
	if c == "" {
		t.Skip("set NEPFLEET_TEST_KUMA_CONTAINER on a host running Kuma")
	}
	u := stackKumaURL(c)
	if strings.Contains(u, c) {
		t.Fatalf("by name from the host: %s", u)
	}
	host := strings.TrimSuffix(strings.TrimPrefix(u, "http://"), ":"+kumaPort)
	if reachable([]string{host}, kumaPort, 2*time.Second) == "" {
		t.Errorf("%s doesn't answer", u)
	}
	t.Log(u)
}
