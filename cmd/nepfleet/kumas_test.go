// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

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
