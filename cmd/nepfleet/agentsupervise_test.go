// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !windows

package main

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/remote"
)

// The daemon's own agent dies (killed, out of memory): the next unlock works
// against a new one, instead of "no SSH agent runs" until a restart.
func TestDeadAgentIsReplacedOnUnlock(t *testing.T) {
	for _, p := range []string{"ssh-agent", "ssh-add", "ssh-keygen"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p + " isn't installed")
		}
	}
	dir := controlTestDir(t)
	t.Setenv("SSH_AUTH_SOCK", "") // the daemon starts its own agent
	key := filepath.Join(os.Getenv("HOME"), ".ssh", "id_ed25519")
	if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "right horse", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := ensureControl(ctx); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "ssh-agent.sock")
	raw, err := os.ReadFile(filepath.Join(dir, "ssh-agent.pid")) //nolint:gosec // the test's own directory
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if !remote.AgentReachable(sock) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	body := map[string]string{"path": key, "passphrase": "right horse"}
	if err := controlCall(ctx, http.MethodPost, "/v1/keys/unlock", body, nil); err != nil {
		t.Fatalf("unlock after the agent died: %v\n%s", err, controlLog(t, dir))
	}
	list := exec.Command("ssh-add", "-l")
	list.Env = append(os.Environ(), "SSH_AUTH_SOCK="+sock)
	if out, err := list.CombinedOutput(); err != nil || !strings.Contains(string(out), "ED25519") {
		t.Errorf("the key isn't in the new agent: %v %s", err, out)
	}
	log := controlLog(t, dir)
	if strings.Count(log, "stopped answering") != 1 {
		t.Errorf("want the replacement logged once:\n%s", log)
	}
}
