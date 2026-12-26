// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNextAt(t *testing.T) {
	at, _ := time.Parse("15:04", "02:30")
	for now, want := range map[string]string{
		"2026-12-24T01:00:00Z": "2026-12-24T02:30:00Z",
		"2026-12-24T02:30:00Z": "2026-12-25T02:30:00Z", // just done
		"2026-12-31T23:59:00Z": "2027-01-01T02:30:00Z",
	} {
		n, _ := time.Parse(time.RFC3339, now)
		if got := nextAt(n, at).Format(time.RFC3339); got != want {
			t.Errorf("after %s: %s, want %s", now, got, want)
		}
	}
}

// Real databases are dumped with the credentials in their containers, the
// dump loads into the next major version, and a failure keeps the last one.
func TestDump(t *testing.T) {
	c, dir, _ := rollbackFleet(t)
	if exec.Command("docker", "volume", "inspect", dumpVolume).Run() == nil {
		t.Skip("this host has a " + dumpVolume + " volume; not touching it")
	}
	st := filepath.Join(dir, "stacks", "web")
	compose := `services:
  pg:
    image: postgres:18-alpine
    environment: {POSTGRES_USER: app, POSTGRES_PASSWORD: secret-pg, POSTGRES_DB: app}
    labels: {nepfleet.dump: postgres}
    healthcheck: {test: ["CMD-SHELL", "pg_isready -h 127.0.0.1 -U app"], interval: 1s, retries: 60}
  maria:
    image: mariadb:12.3
    environment: {MARIADB_USER: app, MARIADB_PASSWORD: secret-ma, MARIADB_DATABASE: app, MARIADB_RANDOM_ROOT_PASSWORD: "1"}
    labels: {nepfleet.dump: mariadb}
    healthcheck: {test: ["CMD", "healthcheck.sh", "--connect", "--innodb_initialized"], interval: 1s, retries: 60}
`
	for name, y := range map[string]string{
		"stack.yaml":   "apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: web}\nspec: {target: local}\n",
		"compose.yaml": compose,
	} {
		if err := os.WriteFile(filepath.Join(st, name), []byte(y), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tgit(t, dir, "commit", "-qam", "databases", "--no-verify")
	ctx := context.Background()
	docker := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command("docker", args...) //nolint:gosec // the test's own containers
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	t.Cleanup(func() {
		removeTestProject(t, c.stateDir)
		_ = exec.Command("docker", "rm", "-fv", "nepfleet-dump-next").Run()
		_ = exec.Command("docker", "volume", "rm", "-f", dumpVolume).Run()
	})
	var log bytes.Buffer
	if err := runApply(ctx, c, []string{"web"}, applyOptions{yes: true, wait: applyWait}, &log, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	docker("", "exec", "web-pg-1", "psql", "-U", "app", "-c", "CREATE TABLE t(v text); INSERT INTO t VALUES ('kept-pg')")
	docker("", "exec", "web-maria-1", "mariadb", "-uapp", "-psecret-ma", "app", "-e", "CREATE TABLE t(v text); INSERT INTO t VALUES ('kept-ma')")
	dump := func() (string, error) {
		t.Helper()
		e, err := c.open()
		if err != nil {
			t.Fatal(err)
		}
		log.Reset()
		err = e.dump(ctx, nil, &log)
		return log.String(), err
	}
	read := func(file string) string {
		return docker("", "run", "--rm", "-v", dumpVolume+":/d:ro", "alpine:3.24", "cat", "/d/web/"+file)
	}
	if out, err := dump(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	pg, ma := read("pg.sql"), read("maria.sql")
	if !strings.Contains(pg, "kept-pg") || !strings.Contains(ma, "kept-ma") {
		t.Fatalf("the rows aren't in the dumps:\n%.2000s\n%.2000s", pg, ma)
	}

	// The next major loads it.
	docker("", "run", "-d", "--name", "nepfleet-dump-next", "-e", "POSTGRES_USER=app", "-e", "POSTGRES_PASSWORD=x", "postgres:19-alpine")
	for i := 0; exec.Command("docker", "exec", "nepfleet-dump-next", "pg_isready", "-h", "127.0.0.1", "-U", "app").Run() != nil; i++ {
		if i > 60 {
			t.Fatal("the next major doesn't start")
		}
		time.Sleep(time.Second)
	}
	docker(pg, "exec", "-i", "nepfleet-dump-next", "psql", "-q", "-U", "app", "-d", "postgres")
	if out := docker("", "exec", "nepfleet-dump-next", "psql", "-U", "app", "-tc", "SELECT v FROM t"); !strings.Contains(out, "kept-pg") {
		t.Errorf("after loading: %s", out)
	}

	// A database that can't be dumped: said, and the last dump stays.
	docker("", "exec", "web-pg-1", "psql", "-U", "app", "-d", "postgres", "-c", "CREATE ROLE boss SUPERUSER LOGIN")
	docker("", "exec", "web-pg-1", "psql", "-U", "boss", "-d", "postgres", "-c", "ALTER ROLE app RENAME TO other")
	if out, err := dump(); err == nil || !strings.Contains(out, "✗ web: pg: dumping:") || !strings.Contains(out, "✓ web: maria in") {
		t.Errorf("a failing dump: %v\n%s", err, out)
	}
	if read("pg.sql") != pg {
		t.Error("a failed dump replaced the last one")
	}
}
