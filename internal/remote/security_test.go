// SPDX-License-Identifier: AGPL-3.0-or-later

package remote

import (
	"bytes"
	"context"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func level(fs []Finding, check string) string {
	for _, f := range fs {
		if f.Check == check {
			return f.Level
		}
	}
	return ""
}

func TestSecurityFindings(t *testing.T) {
	// A hardened machine.
	good := parseSecurity([]byte("ssh_config=1\nssh_password=no\nssh_root=no\nfirewall_known=1\nfirewall=nftables\nban=fail2ban\nlisten_known=1\nlisten=127.0.0.1:5432\nlisten=[::1]:6379\nlisten=0.0.0.0:443\nupdates=1\ndone=1\n"))
	for check, want := range map[string]string{"ssh-password": LevelOK, "ssh-root": LevelOK, "firewall": LevelOK, "updates": LevelOK, "ban": LevelOK} {
		if got := level(good, check); got != want {
			t.Errorf("good %s: %s, want %s", check, got, want)
		}
	}
	for _, f := range good {
		if f.Level == LevelBad {
			t.Errorf("a database on loopback is fine: %+v", f)
		}
	}

	// A careless one. No line in a readable config means OpenSSH's defaults.
	bad := parseSecurity([]byte("ssh_config=1\nssh_password=\nssh_root=yes\nfirewall_known=1\nlisten_known=1\nlisten=0.0.0.0:5432\nlisten=[::]:2375\nlisten=*:6379\nlisten=0.0.0.0:5432\nreboot=1\ndocker=1\nprivileged=watchtower\ndocker_group=alice,bob\ndone=1\n"))
	for check, want := range map[string]string{"ssh-password": LevelBad, "ssh-root": LevelBad, "firewall": LevelWarn, "ports": LevelBad, "reboot": LevelWarn, "docker-privileged": LevelWarn, "docker-group": LevelWarn, "ban": LevelWarn, "updates": LevelWarn} {
		if got := level(bad, check); got != want {
			t.Errorf("bad %s: %s, want %s", check, got, want)
		}
	}
	var b bytes.Buffer
	PrintFindings(&b, bad)
	out := b.String()
	if strings.Count(out, "PostgreSQL") != 1 {
		t.Errorf("a port listed twice must count once:\n%s", out)
	}
	if !strings.HasPrefix(strings.TrimSpace(out), "✗") {
		t.Errorf("worst first:\n%s", out)
	}

	// Without rights, it says so instead of calling it fine.
	blind := parseSecurity([]byte("done=1\n"))
	for _, check := range []string{"ssh-password", "ssh-root", "firewall", "ports"} {
		if got := level(blind, check); got != LevelUnknown {
			t.Errorf("blind %s: %s", check, got)
		}
	}

	// No SSH server: its config doesn't matter.
	off := parseSecurity([]byte("ssh_off=1\nssh_config=1\nssh_password=yes\ndone=1\n"))
	if level(off, "ssh") != LevelOK || level(off, "ssh-password") != "" {
		t.Errorf("no server: %+v", off)
	}

	// Firewall plus Docker: the surprise worth telling.
	if got := level(parseSecurity([]byte("firewall_known=1\nfirewall=ufw\ndocker=1\ndone=1\n")), "firewall-docker"); got != LevelWarn {
		t.Errorf("firewall-docker: %s", got)
	}

	// Remote text can't drive the terminal.
	for _, f := range parseSecurity([]byte("docker=1\nprivileged=\x1b[2Jevil\ndone=1\n")) {
		if strings.ContainsRune(f.Message, 0x1b) {
			t.Errorf("control characters: %q", f.Message)
		}
	}
}

func TestPublishedPorts(t *testing.T) {
	out := []byte("listen_known=1\nlisten=0.0.0.0:5432\nlisten=0.0.0.0:443\nlisten=0.0.0.0:8080\nlisten=0.0.0.0:9000\nlisten=0.0.0.0:22\n" +
		"published=shop|0.0.0.0:5432->5432/tcp, [::]:5432->5432/tcp\n" +
		"published=web|0.0.0.0:443->443/tcp\n" +
		"published=other|0.0.0.0:8080-8081->8080-8081/tcp, 127.0.0.1:7000->7000/tcp\n" +
		"published=|0.0.0.0:9000->9000/tcp\n" +
		"published=quiet|\ndone=1\n")
	text := func(fs []Finding) string {
		var b bytes.Buffer
		PrintFindings(&b, fs)
		return b.String()
	}
	got := text(parseSecurityFor(out, []string{"web"}))
	for _, want := range []string{
		"port 5432 (PostgreSQL) listens beyond this machine, published by Compose project shop: publish it as 127.0.0.1:5432",
		"port 8080 is published by Compose project other, which this fleet doesn't manage",
		"port 9000 is published by a container outside any Compose project",
		"check you expect these: 22, 443",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	// With no fleet to compare with, nothing is called unmanaged.
	if got := text(parseSecurity(out)); strings.Contains(got, "doesn't manage") {
		t.Errorf("no fleet:\n%s", got)
	}
	// Odd text from another machine.
	for _, line := range []string{"x|0.0.0.0:99999999999999999999->1/tcp", "x|0.0.0.0:9-1->1/tcp", "x|0.0.0.0:1-999999->1/tcp", "nonsense"} {
		if owners := publishedPorts([]string{line}); len(owners) > 1 {
			t.Errorf("%q: %d ports", line, len(owners))
		}
	}
}

func TestNewProblems(t *testing.T) {
	fs := []Finding{{Level: LevelBad, Message: "a"}, {Level: LevelBad, Message: "b"}, {Level: LevelWarn, Message: "c"}}
	fresh, now := NewProblems(fs, []string{"a", "gone"})
	if len(fresh) != 1 || fresh[0].Message != "b" || len(now) != 2 {
		t.Errorf("%+v %v", fresh, now)
	}
	// Fixed, then back: reported again.
	_, now = NewProblems(nil, now)
	if fresh, _ := NewProblems(fs, now); len(fresh) != 2 {
		t.Errorf("%+v", fresh)
	}
}

// The report-only hardening checks (#404): time, kernel settings,
// confinement, swap and Docker's log rotation.
func TestHardeningFindings(t *testing.T) {
	out := []byte(strings.Join([]string{
		"docker=1", "log_driver=json-file", "daemon_json=1",
		"timesync=no",
		"sysctl=kernel/kptr_restrict 0", "sysctl=kernel/unprivileged_bpf_disabled 2", "sysctl=fs/protected_symlinks 1",
		"sysctl=kernel/unknown_one 7",
		"mem_kb=2000000", "swap_kb=0",
		"done=1",
	}, "\n"))
	fs := parseSecurity(out)
	for check, want := range map[string]string{
		"time": LevelWarn, "sysctl": LevelWarn, "mac": LevelWarn, "swap": LevelWarn, "docker-logs": LevelWarn,
	} {
		if got := level(fs, check); got != want {
			t.Errorf("%s: %q, want %q", check, got, want)
		}
	}
	for _, f := range fs {
		if f.Check == "sysctl" && (!strings.Contains(f.Message, "kernel.kptr_restrict=0") || strings.Contains(f.Message, "bpf") || strings.Contains(f.Message, "unknown")) {
			t.Errorf("sysctl: %s", f.Message)
		}
		if f.Level == LevelBad && slices.Contains([]string{"time", "sysctl", "mac", "swap", "docker-logs"}, f.Check) {
			t.Errorf("report-only checks must not count as problems: %+v", f)
		}
	}

	good := parseSecurity([]byte("docker=1\nlog_driver=json-file\ndaemon_json=1\nlog_max_size=1\ntimesync=yes\nsysctl=kernel/kptr_restrict 2\nmac=apparmor\nmem_kb=16000000\nswap_kb=0\ndone=1\n"))
	for _, check := range []string{"time", "sysctl", "mac", "docker-logs"} {
		if got := level(good, check); got != LevelOK {
			t.Errorf("good %s: %q", check, got)
		}
	}
	if got := level(good, "swap"); got != "" {
		t.Errorf("swap with enough memory: %q", got)
	}
	if got := level(parseSecurity([]byte("docker=1\nlog_driver=local\ndone=1\n")), "docker-logs"); got != LevelOK {
		t.Errorf("local driver: %q", got)
	}
	// Docker's nftables backend has no DOCKER-USER chain to point to.
	for backend, want := range map[string]string{"nftables": "no DOCKER-USER chain", "iptables+firewalld": "in the DOCKER-USER chain"} {
		fs := parseSecurity([]byte("docker=1\nfirewall_known=1\nfirewall=firewalld\nfw_backend=" + backend + "\ndone=1\n"))
		var msg string
		for _, f := range fs {
			if f.Check == "firewall-docker" {
				msg = f.Message
			}
		}
		if !strings.Contains(msg, want) {
			t.Errorf("%s: %q", backend, msg)
		}
	}
}

func TestSecurityScriptRuns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	got, err := CheckSecurity(context.Background(), func(ctx context.Context, script string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "sh", "-s")
		cmd.Stdin = strings.NewReader(script)
		return cmd.Output()
	})
	if err != nil || len(got) == 0 {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := CheckSecurity(context.Background(), func(context.Context, string) ([]byte, error) { return []byte("garbage"), nil }); err == nil {
		t.Error("an incomplete answer must not read as a clean bill of health")
	}
}
