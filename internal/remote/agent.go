// SPDX-License-Identifier: AGPL-3.0-or-later

package remote

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// SSH runs with BatchMode, as nobody can answer a prompt there. A key with a
// passphrase therefore has to be in an SSH agent: when none runs, NepFleet
// starts its own, and unlocking a key adds it there for a while.

// AskpassEnv carries a passphrase to `nepfleet askpass`, the SSH_ASKPASS helper
// ssh-add runs, in that one child process's environment only.
const AskpassEnv = "NEPFLEET_ASKPASS" //nolint:gosec // the name of a variable, not a credential

// AskpassOnceEnv names a file askpass removes before answering: ssh-add asks
// again after a wrong passphrase, and gets an empty answer then, which ends it.
const AskpassOnceEnv = "NEPFLEET_ASKPASS_ONCE" //nolint:gosec // the name of a variable, not a credential

// KeyLifetime is how long an unlocked key stays in the agent.
const KeyLifetime = 8 * time.Hour

// LockedKeyError is a refused login where a key ssh would offer has a
// passphrase and isn't in the agent: unlocking it is the way in.
type LockedKeyError struct {
	Target Target
	Keys   []string
}

// Is makes a locked key a refused login too (ErrLoginRefused).
func (e *LockedKeyError) Is(target error) bool { return target == ErrLoginRefused }

func (e *LockedKeyError) Error() string {
	return fmt.Sprintf("%s: SSH refused the login, and your key %s has a passphrase. Unlock it for NepFleet: the app asks for it, and on the command line run nepfleet key unlock", e.Target, strings.Join(e.Keys, ", "))
}

// ErrNotUnlockable is the one answer for any path that isn't a private key in
// ~/.ssh: the reason would tell a caller which files exist.
var ErrNotUnlockable = errors.New("only private keys directly in ~/.ssh can be unlocked")

// ErrWrongPassphrase means ssh-add refused the passphrase.
var ErrWrongPassphrase = errors.New("that passphrase doesn't unlock the key")

// AgentReachable says whether an SSH agent answers on sock.
func AgentReachable(sock string) bool {
	return sock != "" && dialAgent(sock) == nil
}

// dialAgent connects to an agent's socket once: nil when it answers. A
// variable for tests.
var dialAgent = func(sock string) error {
	c, err := net.DialTimeout("unix", sock, time.Second) //nolint:gosec // a local agent socket of this user, not a network address
	if err != nil {
		return err
	}
	return c.Close()
}

// agentGone says whether a failed dial means there is no agent any more:
// nothing listens on the socket, or it is gone. Anything else (a timeout, a
// full backlog) is an agent that is there but busy, as when the machine is
// swapping: replacing that one would throw its unlocked keys away.
func agentGone(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist)
}

// StartAgent runs an ssh-agent on a socket in dir, which only the owner may use,
// until stop is called.
func StartAgent(dir string) (sock string, stop func(), err error) {
	sock, _, stop, err = StartOwnAgent(dir)
	return sock, stop, err
}

// AdoptAgent is the stop of an agent a process before this one started, and
// handed on with exec (so it is still this process's child): StartOwnAgent's
// pid and socket.
func AdoptAgent(sock string, pid int) func() {
	p, err := os.FindProcess(pid)
	if err == nil {
		// Reaped whenever it ends, killed or not (fails at once unless it is
		// our child, which is fine).
		go func() { _, _ = p.Wait() }()
	}
	return func() {
		// Killed only while its socket answers: a pid of an agent that's gone
		// may belong to something else by now.
		if err == nil && AgentReachable(sock) {
			_ = p.Kill()
		}
		_ = os.Remove(sock)
		_ = os.Remove(filepath.Join(filepath.Dir(sock), "ssh-agent.pid"))
	}
}

// StartOwnAgent is StartAgent, also saying the agent's pid, for AdoptAgent.
func StartOwnAgent(dir string) (sock string, pid int, stop func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, nil, err
	}
	sock = filepath.Join(dir, "ssh-agent.sock")
	pidFile := filepath.Join(dir, "ssh-agent.pid")
	// Left by a daemon that ended without stopping it (killed, or its
	// handover failed): keep using it, rather than leave it running with keys
	// nobody can reach, and stop it when done, as if it were ours.
	if AgentReachable(sock) {
		raw, _ := os.ReadFile(pidFile) //nolint:gosec // our own directory
		if n, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && n > 0 {
			return sock, n, AdoptAgent(sock, n), nil
		}
		return sock, 0, func() {}, nil
	}
	_ = os.Remove(sock)
	cmd := exec.Command("ssh-agent", "-D", "-a", sock) //nolint:gosec // a fixed program, our own socket path
	cmd.Stdout, cmd.Stderr = nil, nil
	if err := cmd.Start(); err != nil {
		return "", 0, nil, fmt.Errorf("starting ssh-agent: %w", err)
	}
	// Within 10 s: on a machine that is swapping, a new agent takes a while.
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if AgentReachable(sock) {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
			return sock, cmd.Process.Pid, func() {
				_ = cmd.Process.Kill()
				_, _ = cmd.Process.Wait()
				_ = os.Remove(sock)
				_ = os.Remove(pidFile)
			}, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	return "", 0, nil, errors.New("ssh-agent didn't start")
}

// identityFiles are the keys ssh would offer to t, from `ssh -G`, and the
// agent it would ask (IdentityAgent), if the config names one.
func (s SSH) identityFiles(ctx context.Context, t Target) (files []string, agent string) {
	args := []string{"-G"}
	if s.ConfigFile != "" {
		args = append(args, "-F", s.ConfigFile)
	}
	if t.Port != 0 {
		args = append(args, "-p", fmt.Sprint(t.Port))
	}
	if t.User != "" {
		args = append(args, "-l", t.User)
	}
	out, err := exec.CommandContext(ctx, "ssh", append(args, "--", t.Host)...).Output() //nolint:gosec // names checked in ParseTarget, after "--"
	if err != nil {
		return nil, ""
	}
	home, _ := os.UserHomeDir()
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), " ")
		if ok && k == "identityagent" {
			agent = v
			continue
		}
		if !ok || k != "identityfile" {
			continue
		}
		if rest, ok := strings.CutPrefix(v, "~/"); ok && home != "" {
			v = filepath.Join(home, rest)
		}
		if fi, err := os.Stat(v); err == nil && fi.Mode().IsRegular() && !slices.Contains(files, v) {
			files = append(files, v)
		}
	}
	return files, agent
}

// Encrypted says whether a private key has a passphrase.
func Encrypted(ctx context.Context, path string) bool {
	cmd := exec.CommandContext(ctx, "ssh-keygen", "-y", "-P", "", "-f", path) //nolint:gosec // a key path, as one argument
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	return err != nil && strings.Contains(strings.ToLower(stderr.String()), "passphrase")
}

// AgentKeys lists the fingerprints the agent on SSH_AUTH_SOCK holds.
func AgentKeys(ctx context.Context) []string { return inAgent(ctx) }

// inAgent lists the fingerprints the agent holds.
func inAgent(ctx context.Context) []string {
	out, _ := exec.CommandContext(ctx, "ssh-add", "-l").Output()
	var fps []string
	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) >= 2 {
			fps = append(fps, f[1])
		}
	}
	return fps
}

// fingerprint is a key's, from its .pub file next to it, if there is one.
func fingerprint(ctx context.Context, path string) string {
	out, err := exec.CommandContext(ctx, "ssh-keygen", "-l", "-f", path+".pub").Output() //nolint:gosec // a key path, as one argument
	if f := strings.Fields(string(out)); err == nil && len(f) >= 2 {
		return f[1]
	}
	return ""
}

// lockedKeys are the keys ssh would offer to t that have a passphrase, aren't
// in the agent, and can be unlocked here (in ~/.ssh). None when the SSH config
// names another agent (IdentityAgent), as keys added to ours wouldn't be used.
func (s SSH) lockedKeys(ctx context.Context, t Target) []string {
	files, agent := s.identityFiles(ctx, t)
	if agent != "" && agent != "SSH_AUTH_SOCK" && agent != "$SSH_AUTH_SOCK" {
		return nil
	}
	loaded := inAgent(ctx)
	var locked []string
	for _, f := range files {
		if _, err := UnlockableKey(f); err != nil {
			continue
		}
		if fp := fingerprint(ctx, f); fp != "" && slices.Contains(loaded, fp) {
			continue
		}
		if Encrypted(ctx, f) {
			locked = append(locked, f)
		}
	}
	// As ssh in a terminal does: only the keys the machine would take. The
	// others' passphrases would be asked for nothing.
	if len(locked) > 1 {
		if ok := s.acceptedKeys(ctx, t); len(ok) > 0 {
			if taken := slices.DeleteFunc(slices.Clone(locked), func(f string) bool { return !slices.Contains(ok, f) }); len(taken) > 0 {
				return taken
			}
		}
	}
	return locked
}

// acceptedRe is ssh -v's note that the server would take a public key, which
// it asks before any private key (or passphrase) is needed.
var acceptedRe = regexp.MustCompile(`(?m)^debug1: Server accepts key: (\S+)`)

// acceptedKeys are the key files t accepts for its user, as ssh -v reports
// them while trying; none when that can't be told.
func (s SSH) acceptedKeys(ctx context.Context, t Target) []string {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := s.Args(t)
	// The command at the end (sh -s) goes: nothing runs, only the login is tried.
	// Its own connection, not a shared one: the login is what it looks at (ssh
	// takes the first value of an option).
	args = append([]string{"-v", "-o", "ControlPath=none"}, args[:len(args)-2]...)
	args = append(args, "true")
	cmd := exec.CommandContext(ctx, "ssh", args...) //nolint:gosec // names checked in ParseTarget, after "--"
	cmd.Stdin = nil
	var stderr bytes.Buffer
	cmd.Stderr = &limitWriter{w: &stderr, n: 64 << 10}
	_ = cmd.Run()
	var out []string
	for _, m := range acceptedRe.FindAllStringSubmatch(stderr.String(), -1) {
		out = append(out, m[1])
	}
	return out
}

// UnlockableKey checks that path is a private key in the user's ~/.ssh, the
// only keys unlocking takes, and returns it resolved.
func UnlockableKey(path string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(filepath.Join(home, ".ssh"))
	if err != nil {
		return "", ErrNotUnlockable
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		path = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(path) {
		return "", ErrNotUnlockable
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", ErrNotUnlockable
	}
	if filepath.Dir(resolved) != dir {
		return "", ErrNotUnlockable
	}
	if fi, err := os.Stat(resolved); err != nil || !fi.Mode().IsRegular() || strings.HasSuffix(resolved, ".pub") {
		return "", ErrNotUnlockable
	}
	return resolved, nil
}

// ErrNoAgent means no SSH agent answers on SSH_AUTH_SOCK. The control daemon
// supervises its own and starts a new one instead; the CLI says this.
var ErrNoAgent = errors.New("no SSH agent runs: start one (or the NepFleet app), then try again")

// Unlock adds a key to the agent for lifetime, with its passphrase given to
// ssh-add through askpass (a program answering with $NEPFLEET_ASKPASS): never
// as an argument, and only in that child's environment.
func Unlock(ctx context.Context, path, passphrase, askpass string, lifetime time.Duration) error {
	key, err := UnlockableKey(path)
	if err != nil {
		return err
	}
	if strings.ContainsAny(passphrase, "\n\x00") || passphrase == "" {
		return ErrWrongPassphrase
	}
	if !AgentReachable(os.Getenv("SSH_AUTH_SOCK")) {
		return ErrNoAgent
	}
	once, err := os.CreateTemp("", "nepfleet-askpass-")
	if err != nil {
		return err
	}
	_ = once.Close()
	defer func() { _ = os.Remove(once.Name()) }()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh-add", "-t", fmt.Sprint(int(lifetime.Seconds())), key) //nolint:gosec // a checked key path, as one argument
	cmd.Env = append(os.Environ(), "SSH_ASKPASS="+askpass, "SSH_ASKPASS_REQUIRE=force",
		AskpassEnv+"="+passphrase, AskpassOnceEnv+"="+once.Name())
	cmd.Stdin = nil
	out, err := cmd.CombinedOutput()
	if err != nil {
		// askpass answered (it removes the file then), and ssh-add still failed:
		// it asked again, so the passphrase was wrong.
		_, statErr := os.Stat(once.Name())
		if errors.Is(statErr, os.ErrNotExist) || bytes.Contains(bytes.ToLower(out), []byte("bad passphrase")) {
			return ErrWrongPassphrase
		}
		return fmt.Errorf("ssh-add: %s", Clean(strings.ReplaceAll(string(out), passphrase, "••••••")))
	}
	return nil
}
