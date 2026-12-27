// SPDX-License-Identifier: AGPL-3.0-or-later

package remote

import (
	"errors"
	"fmt"
)

// sshHardenFile is NepFleet's drop-in for sshd. Early in the order: sshd
// takes the first value it reads, and distributions put their own (Ubuntu's
// 50-cloud-init.conf turns passwords on) later.
const sshHardenFile = "/etc/ssh/sshd_config.d/10-nepfleet.conf"

// SSHHardenPlan turns off SSH password logins, and root logins except with
// a key when this connection is root's (security check: ssh-password,
// ssh-root). The connection that plans it already logs in with a key; each
// later step is a new login, so the last one proves keys still work.
func SSHHardenPlan(r *Report) ([]Step, error) {
	if r.Kernel != "Linux" {
		return nil, fmt.Errorf("NepFleet changes sshd on Linux hosts; this is %s", r.Kernel)
	}
	if !r.Root && !r.Sudo && !r.SudoPassword {
		return nil, errors.New("changing sshd needs root: log in as root, or as a user who may use sudo")
	}
	root := "no"
	if r.Root {
		// Never lock out the login this connection uses.
		root = "prohibit-password"
	}
	conf := "# Written by NepFleet (Fleets: Turn off SSH password logins). Remove this file to undo.\n" +
		"PasswordAuthentication no\nKbdInteractiveAuthentication no\nPermitRootLogin " + root + "\n"
	return []Step{
		{Text: "turn off password logins and " + map[bool]string{true: "root logins with a password", false: "root logins"}[r.Root] +
			" in " + sshHardenFile + ", check the config (sshd -t) and reload sshd; open sessions stay. " +
			"It undoes itself after " + sshRevertText + " unless the next login works", Root: true,
			Script: sshHardenScript(conf)},
		// A connection of its own: one shared with step 1 was opened
		// before the change and proves nothing.
		{Text: "log in again with your key, to check it still works, and keep the change",
			Root: true, NewLogin: true, Script: sshKeepScript},
	}, nil
}

// The dead-man switch: the change is undone after sshRevertAfter unless a
// new login removes sshRevertArmed. A login that fails can't, so a config
// that locks the key out goes away by itself. Under /run: a reboot in
// between keeps the change, which the reboot's own login then shows.
const (
	sshRevertText  = "3 minutes"
	sshRevertArmed = "/run/nepfleet-ssh-revert.armed"
	// What the switch goes back to: the drop-in from before the first
	// unconfirmed run (saved), or that there was none (none).
	sshRevertSaved = "/run/nepfleet-ssh-revert.saved"
	sshRevertNone  = "/run/nepfleet-ssh-revert.none"
	sshRevertRun   = "/run/nepfleet-ssh-revert.sh"
)

// sshRevertAfter is in seconds; a test shortens it.
var sshRevertAfter = 180

// sshReload makes sshd read its config again, keeping open sessions: the
// service manager, else a HUP to the listening daemon only (by its pidfile).
// pkill would also hit each session's sshd, which drops it on OpenSSH < 9.8.
const sshReload = "systemctl reload sshd 2>/dev/null || systemctl reload ssh 2>/dev/null || " +
	"rc-service sshd reload 2>/dev/null || service ssh reload 2>/dev/null || service sshd reload 2>/dev/null || " +
	"{ p=$(cat /run/sshd.pid 2>/dev/null || cat /var/run/sshd.pid 2>/dev/null) && [ -n \"$p\" ] && kill -HUP \"$p\"; }"

// sshRestore puts back what the switch saved.
const sshRestore = "if [ -f " + sshRevertSaved + " ]; then mv -f " + sshRevertSaved + " " + sshHardenFile + "; else rm -f " + sshHardenFile + "; fi; rm -f " + sshRevertNone

// sshRevert puts the previous drop-in back, if the switch is still armed.
func sshRevert() string {
	return "#!/bin/sh\n" +
		"sleep " + fmt.Sprint(sshRevertAfter) + "\n" +
		// Only its own arming: an earlier run's switch, still asleep, must not
		// fire on this one's before its time.
		"[ \"$(cat " + sshRevertArmed + " 2>/dev/null)\" = \"$1\" ] || exit 0\n" +
		sshRestore + "\n" +
		"rm -f " + sshRevertArmed + "\n" +
		sshReload + "\n" +
		"logger -t nepfleet 'no login confirmed the SSH change: put the previous sshd config back' 2>/dev/null || true\n"
}

func sshHardenScript(conf string) string {
	return "grep -qiE '^[[:space:]]*Include[[:space:]]+/etc/ssh/sshd_config\\.d/\\*\\.conf' /etc/ssh/sshd_config || " +
		"{ echo 'sshd_config does not include /etc/ssh/sshd_config.d/*.conf: add PasswordAuthentication no there yourself' >&2; exit 1; }\n" +
		"mkdir -p /etc/ssh/sshd_config.d\n" +
		// The file as it is now, for this run's own checks to go back to:
		// an earlier unconfirmed run's config may be live, and its switch
		// stays armed until this run's checks pass.
		"cur=$(mktemp)\n" +
		"if [ -f " + sshHardenFile + " ]; then cp -p " + sshHardenFile + " \"$cur\"; had=1; else had=0; fi\n" +
		"undo() { if [ $had = 1 ]; then cp -p \"$cur\" " + sshHardenFile + "; else rm -f " + sshHardenFile + "; fi; rm -f \"$cur\"; }\n" +
		"printf '%s' " + shQuote(conf) + " > " + sshHardenFile + "\n" +
		"chmod 644 " + sshHardenFile + "\n" +
		"sshd=$(command -v sshd || echo /usr/sbin/sshd)\n" +
		"if ! \"$sshd\" -t; then\n" +
		"  undo; echo 'sshd -t refused the config; nothing changed' >&2; exit 1\n" +
		"fi\n" +
		"\"$sshd\" -T 2>/dev/null | grep -qx 'passwordauthentication no' || { undo; echo 'another sshd setting still allows passwords (it comes first): check sshd -T; nothing changed' >&2; exit 1; }\n" +
		// What to go back to: only the first unconfirmed run records it, so
		// a second one goes back to the same, not to the first one's config.
		"if [ ! -f " + sshRevertArmed + " ]; then\n" +
		"  rm -f " + sshRevertSaved + " " + sshRevertNone + "\n" +
		"  if [ $had = 1 ]; then cp -p \"$cur\" " + sshRevertSaved + "; else : > " + sshRevertNone + "; fi\n" +
		"fi\n" +
		"rm -f \"$cur\"\n" +
		// Armed before the reload: from then on a bad config can lock out.
		// A new id: an earlier switch still asleep then exits.
		"printf '%s' " + shQuote(sshRevert()) + " > " + sshRevertRun + "\n" +
		"id=$$-$(date +%s)\n" +
		"printf '%s' \"$id\" > " + sshRevertArmed + "\n" +
		// Its own unit, so the end of this session doesn't end it.
		"if command -v systemd-run >/dev/null 2>&1 && systemd-run --quiet --collect --unit=nepfleet-ssh-revert-$$ /bin/sh " + sshRevertRun + " \"$id\" 2>/dev/null; then :\n" +
		"else setsid nohup /bin/sh " + sshRevertRun + " \"$id\" >/dev/null 2>&1 < /dev/null & fi\n" +
		sshReload + "\n"
}

// sshKeepScript runs over a new login: it worked, so the change stays.
var sshKeepScript = "rm -f " + sshRevertArmed + " " + sshRevertSaved + " " + sshRevertNone + "\n" +
	"grep -qx 'PasswordAuthentication no' " + sshHardenFile + " || { echo 'the change was already undone: the login took longer than " + sshRevertText + "; run it again' >&2; exit 1; }\n"
