// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/remote"
)

// askpass answers once with the passphrase, then empty, so ssh-add stops
// asking after a wrong one.
func TestAskpass(t *testing.T) {
	once := filepath.Join(t.TempDir(), "once")
	if err := os.WriteFile(once, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(remote.AskpassEnv, "s3cret")
	t.Setenv(remote.AskpassOnceEnv, once)
	var out bytes.Buffer
	if err := cmdAskpass(&out); err != nil || out.String() != "s3cret\n" {
		t.Fatalf("first: %q %v", out.String(), err)
	}
	out.Reset()
	if err := cmdAskpass(&out); err != nil || out.String() != "\n" {
		t.Errorf("second: %q %v", out.String(), err)
	}
	t.Setenv(remote.AskpassEnv, "")
	if err := cmdAskpass(&out); err == nil {
		t.Error("without a passphrase it must fail")
	}
}

// TestMain lets this test binary stand in for nepfleet as SSH_ASKPASS: ssh-add
// runs it with its prompt as the only argument, as it runs the real binary.
// With testCLIEnv it is nepfleet itself, e.g. the daemon ensureControl starts.
const testCLIEnv = "NEPFLEET_TEST_CLI"

// With testVersionEnv it reports the version in that file, as another build
// ("0.1.5 nohandoff": one from before handovers). With testExecEnv a
// handover execs that path instead (one that fails, for tests).
const (
	testVersionEnv = "NEPFLEET_TEST_VERSION_FILE"
	testExecEnv    = "NEPFLEET_TEST_HANDOFF_EXE"
)

func TestMain(m *testing.M) {
	if f := os.Getenv(testVersionEnv); f != "" {
		if raw, err := os.ReadFile(f); err == nil { //nolint:gosec // the test's own file
			fields := strings.Fields(string(raw))
			if len(fields) > 0 {
				version = fields[0]
			}
			if len(fields) > 1 && fields[1] == "nohandoff" {
				handoffLevel = 0
			}
		}
	}
	handoffExecTarget = os.Getenv(testExecEnv)
	if os.Getenv(remote.AskpassOnceEnv) != "" || os.Getenv(testCLIEnv) != "" {
		if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// The whole way: a real ssh-add asks this binary for the passphrase.
func TestUnlockThroughSSHAdd(t *testing.T) {
	for _, p := range []string{"ssh-agent", "ssh-add", "ssh-keygen"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p + " isn't installed")
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	key := filepath.Join(home, ".ssh", "id_ed25519")
	if err := os.Mkdir(filepath.Dir(key), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "right horse", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	sock, stop, err := remote.StartAgent(filepath.Join(home, "a"))
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	t.Setenv("SSH_AUTH_SOCK", sock)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := remote.Unlock(ctx, key, "wrong", self, time.Minute); !errors.Is(err, remote.ErrWrongPassphrase) {
		t.Errorf("wrong passphrase: %v", err)
	}
	if err := remote.Unlock(ctx, key, "right horse", self, time.Minute); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if out, _ := exec.Command("ssh-add", "-l").Output(); !strings.Contains(string(out), "ED25519") {
		t.Errorf("not in the agent: %s", out)
	}
}

// key unlock uses the control daemon's own agent when it answers, with no
// SSH_AUTH_SOCK in the shell (#471): that's the agent its tunnels use.
func TestKeyUnlockUsesDaemonAgent(t *testing.T) {
	if _, err := exec.LookPath("ssh-agent"); err != nil {
		t.Skip("ssh-agent isn't installed")
	}
	dir := t.TempDir()
	t.Setenv("NEPFLEET_CONTROL_DIR", dir)
	t.Setenv("SSH_AUTH_SOCK", "")
	var out bytes.Buffer
	// No daemon: the advice to start one.
	err := cmdKeyUnlock([]string{"unlock", filepath.Join(dir, "k")}, &out, &out)
	if err == nil || !strings.Contains(err.Error(), "no SSH agent runs here") {
		t.Fatalf("without an agent: %v", err)
	}
	sock, stop, err := remote.StartAgent(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	out.Reset()
	// The test has no terminal, so it stops at the passphrase: past the agent.
	err = cmdKeyUnlock([]string{"unlock", filepath.Join(dir, "k")}, &out, &out)
	if err != nil && strings.Contains(err.Error(), "no SSH agent runs here") {
		t.Fatalf("the daemon's agent wasn't used: %v", err)
	}
	if got := os.Getenv("SSH_AUTH_SOCK"); got != sock {
		t.Errorf("SSH_AUTH_SOCK = %q, want the daemon's %q", got, sock)
	}
	if !strings.Contains(out.String(), "daemon's SSH agent") {
		t.Errorf("output: %q", out.String())
	}
}
