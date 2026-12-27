// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"strings"
	"testing"
)

func TestJoinAPINetwork(t *testing.T) {
	id := strings.Repeat("ab", 32)
	fake := func(known bool, calls *[]string) func(args ...string) (string, error) {
		return func(args ...string) (string, error) {
			*calls = append(*calls, strings.Join(args[:2], " "))
			if args[0] == "container" && !known {
				return "Error response from daemon: No such container: " + id, errors.New("exit status 1")
			}
			return "", nil
		}
	}

	// A container of another Docker (Docker in Docker): one plain line,
	// nothing created, no warning about the listen address.
	var calls []string
	var out strings.Builder
	joinAPINetworkWith(id, "127.0.0.1:7480", &out, fake(false, &calls))
	if len(calls) != 1 || !strings.Contains(out.String(), "isn't one of the Docker it manages") || strings.Contains(out.String(), "listening on") {
		t.Errorf("other Docker: %q %q", calls, out.String())
	}

	// Its own Docker: the network is joined.
	calls, out = nil, strings.Builder{}
	joinAPINetworkWith(id, ":7480", &out, fake(true, &calls))
	if strings.Join(calls, ",") != "container inspect,network inspect,network connect" || out.Len() != 0 {
		t.Errorf("own Docker: %q %q", calls, out.String())
	}
}
