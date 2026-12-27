// SPDX-License-Identifier: AGPL-3.0-or-later

package remote

import (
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
}
