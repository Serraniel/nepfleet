// SPDX-License-Identifier: AGPL-3.0-or-later

package remote

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestSSHHardenPlan(t *testing.T) {
	steps, err := SSHHardenPlan(&Report{Kernel: "Linux", Sudo: true, User: "me"})
	if err != nil || len(steps) != 2 || !steps[0].Root || !steps[1].Root {
		t.Fatalf("%+v %v", steps, err)
	}
	s := steps[0].Script
	for _, want := range []string{"PasswordAuthentication no", "PermitRootLogin no", "sshd -t", "sshd_config.d/\\*\\.conf", "reload"} {
		if !strings.Contains(s, want) && !strings.Contains(s, strings.ReplaceAll(want, `\`, "")) {
			t.Errorf("no %q in %s", want, s)
		}
	}
	// Root's own login with a key must stay possible.
	rootSteps, _ := SSHHardenPlan(&Report{Kernel: "Linux", Root: true, User: "root"})
	if !strings.Contains(rootSteps[0].Script, "PermitRootLogin prohibit-password") || strings.Contains(rootSteps[0].Script, "PermitRootLogin no") {
		t.Errorf("root: %s", rootSteps[0].Script)
	}
	if _, err := SSHHardenPlan(&Report{Kernel: "Linux"}); err == nil {
		t.Error("planned without root or sudo")
	}
	// The confirming login is a new one, not step 1's shared connection;
	// and no reload signals every sshd (open sessions on OpenSSH < 9.8).
	if steps[0].NewLogin || !steps[1].NewLogin {
		t.Errorf("new login: %v %v", steps[0].NewLogin, steps[1].NewLogin)
	}
	if strings.Contains(s, "pkill") {
		t.Error("pkill reaches session sshds")
	}
}

// A step marked NewLogin runs ssh without the shared connection.
func TestNewLoginArgs(t *testing.T) {
	s := SSH{ControlDir: "/tmp/x"}
	tg := Target{Host: "h"}
	if a := strings.Join(s.runArgs(context.Background(), tg), " "); !strings.Contains(a, "ControlMaster=auto") || strings.Contains(a, "ControlPath=none") {
		t.Errorf("shared: %s", a)
	}
	a := s.runArgs(withNewLogin(context.Background()), tg)
	// ssh takes an option's first value: the fresh login's come first.
	if strings.Join(a[:4], " ") != "-o ControlMaster=no -o ControlPath=none" {
		t.Errorf("new login: %q", a)
	}
	var got []context.Context
	run := func(ctx context.Context, _ string) ([]byte, error) { got = append(got, ctx); return nil, nil }
	steps := []Step{{Text: "a", Script: "true"}, {Text: "b", Script: "true", NewLogin: true}}
	if err := RunBootstrap(context.Background(), run, &Report{Root: true}, steps, io.Discard, ""); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || newLogin(got[0]) || !newLogin(got[1]) {
		t.Errorf("contexts: %v", got)
	}
}

// The dead-man switch on a real sshd, in a container of its own.
func TestSSHHardenRevertsWithoutLogin(t *testing.T) {
	if os.Getenv("NEPFLEET_TEST_DOCKER") == "" {
		t.Skip("set NEPFLEET_TEST_DOCKER to run with Docker")
	}
	old := sshRevertAfter
	sshRevertAfter = 3
	t.Cleanup(func() { sshRevertAfter = old })
	name := "nepfleet-sshharden-test"
	_ = exec.Command("docker", "rm", "-f", name).Run()
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
	if out, err := exec.Command("docker", "run", "-d", "--name", name, "alpine:3.23", "sleep", "600").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	sh := func(script string) (string, error) {
		cmd := exec.Command("docker", "exec", "-i", name, "sh")
		cmd.Stdin = strings.NewReader(script)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if out, err := sh("apk add -q openssh-server >/dev/null && ssh-keygen -A >/dev/null && mkdir -p /etc/ssh/sshd_config.d && " +
		"{ grep -q '^Include /etc/ssh/sshd_config.d/\\*.conf' /etc/ssh/sshd_config || sed -i '1i Include /etc/ssh/sshd_config.d/*.conf' /etc/ssh/sshd_config; } && /usr/sbin/sshd"); err != nil {
		t.Fatalf("setup: %v %s", err, out)
	}
	listener, err := sh("sleep 1; cat /run/sshd.pid")
	if err != nil || listener == "" {
		t.Fatalf("no sshd pid: %v %s", err, listener)
	}
	steps, err := SSHHardenPlan(&Report{Kernel: "Linux", Root: true, User: "root"})
	if err != nil {
		t.Fatal(err)
	}
	harden := func() {
		t.Helper()
		if out, err := sh(stepScript(steps[0], true, "")); err != nil {
			t.Fatalf("harden: %v %s", err, out)
		}
	}
	keep := func() (string, error) { return sh(stepScript(steps[1], true, "")) }
	drop := func() string {
		out, _ := sh("cat " + sshHardenFile + " 2>/dev/null || echo ABSENT")
		return out
	}
	before := func(s string) {
		t.Helper()
		script := "rm -f " + sshHardenFile + "\n"
		if s != "" {
			script = "printf '%s\\n' '" + s + "' > " + sshHardenFile + "\n"
		}
		if out, err := sh(script); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	wait := func() { time.Sleep(time.Duration(sshRevertAfter+2) * time.Second) }

	// A login confirms it: the change stays.
	before("")
	harden()
	if out, err := keep(); err != nil {
		t.Fatalf("keep: %v %s", err, out)
	}
	wait()
	if d := drop(); !strings.Contains(d, "PasswordAuthentication no") {
		t.Errorf("confirmed change undone: %q", d)
	}
	if out, _ := sh("ls /run/nepfleet-ssh-revert.armed /run/nepfleet-ssh-revert.saved 2>/dev/null"); out != "" {
		t.Errorf("left: %s", out)
	}

	// No login: back to no drop-in at all.
	before("")
	harden()
	wait()
	if d := drop(); d != "ABSENT" {
		t.Errorf("not undone: %q", d)
	}
	// Too late to keep it.
	if out, err := keep(); err == nil || !strings.Contains(out, "already undone") {
		t.Errorf("late keep: %v %s", err, out)
	}

	// No login, with a drop-in there before; twice in a row, it still goes
	// back to the first one.
	before("# mine")
	harden()
	harden()
	wait()
	if d := drop(); d != "# mine" {
		t.Errorf("not the previous drop-in: %q", d)
	}

	// Twice without a drop-in before: back to none, not to the first run's.
	before("")
	harden()
	harden()
	wait()
	if d := drop(); d != "ABSENT" {
		t.Errorf("twice from none: %q", d)
	}

	// A second run whose checks fail leaves the first run's switch armed:
	// its unconfirmed config still goes away.
	before("")
	harden()
	if out, err := sh("printf 'NoSuchOption yes\\n' > /etc/ssh/sshd_config.d/99-broken.conf"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if out, err := sh(stepScript(steps[0], true, "")); err == nil || !strings.Contains(out, "refused") {
		t.Errorf("broken config accepted: %v %s", err, out)
	}
	if out, err := sh("rm -f /etc/ssh/sshd_config.d/99-broken.conf"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	wait()
	if d := drop(); d != "ABSENT" {
		t.Errorf("the first run's switch was lost: %q", d)
	}
	// Reloads left one listener running, the one its pidfile names (started
	// without -D here, a HUP re-executes it as a new daemon; under systemd
	// it keeps its pid).
	if out, err := sh("kill -0 $(cat /run/sshd.pid) && ps -o stat,args | grep '[l]istener' | grep -vc '^Z'"); err != nil || out != "1" {
		t.Errorf("listeners: %v %s (first was %s)", err, out, listener)
	}
}
