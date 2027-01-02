// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/Serraniel/nepfleet/internal/notify"
	"github.com/Serraniel/neptide/pkg/snapshot"
)

// Logical dumps of the stacks' databases, next to the volume copies that
// volume-backup takes. NepFleet runs them, as it has the Docker socket:
// volume-backup's proxy allows no exec on purpose, and its tool calls nobody
// when a backup starts, so the dump runs at a time before it.

// dumpLabel on a database service names what it runs: a key of dumpCommands.
const dumpLabel = "nepfleet.dump"

// dumpVolume holds one <stack>/<service>.sql per database, always the newest.
// volume-backup takes every volume, so this one too, encrypted with the rest.
const dumpVolume = "nepfleet-dumps"

// dumpAt is when serve dumps: half an hour before volume-backup's default.
const dumpAt = "02:30"

// dumpCommands run in the database's container, with the credentials it has.
// Without a root password, MariaDB and MySQL dump the image's own database.
var dumpCommands = map[string]string{
	"postgres": `exec pg_dumpall -U "${POSTGRES_USER:-postgres}"`,
	"mariadb":  mysqlDump("mariadb-dump", "MARIADB"),
	"mysql":    mysqlDump("mysqldump", "MYSQL"),
}

func mysqlDump(bin, prefix string) string {
	return strings.NewReplacer("BIN", bin, "P_", prefix+"_").Replace(
		`if [ -n "$P_ROOT_PASSWORD" ]; then export MYSQL_PWD="$P_ROOT_PASSWORD"; set -- -u root --all-databases; ` +
			`else export MYSQL_PWD="$P_PASSWORD"; set -- -u "$P_USER" --databases "$P_DATABASE"; fi; ` +
			`exec BIN --single-transaction --routines "$@"`)
}

// database is a running container with the dump label.
type database struct{ id, stack, service, kind string }

func (d database) file() string { return d.stack + "/" + d.service + ".sql" }

func cmdDump(args []string, stdout, stderr io.Writer) error {
	var c common
	fs := flag.NewFlagSet("dump", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c.register(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	e, err := c.open()
	if err != nil {
		return err
	}
	return e.dump(context.Background(), fs.Args(), stdout)
}

// dump dumps the labelled databases of the named stacks, or of all of this
// host. One that fails keeps its last dump and doesn't stop the others.
func (e *env) dump(ctx context.Context, names []string, log io.Writer) error {
	stacks, err := e.stacks(names)
	if err != nil {
		return err
	}
	all, err := databases(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, s := range stacks {
		for _, d := range all {
			if d.stack != s.Metadata.Name {
				continue
			}
			if err := dumpDatabase(ctx, d); err != nil {
				errs = append(errs, fmt.Errorf("%s: %s: %w", d.stack, d.service, err))
				fmt.Fprintf(log, "✗ %s: %s: %v\n", d.stack, d.service, err)
				continue
			}
			fmt.Fprintf(log, "✓ %s: %s in %s:/%s\n", d.stack, d.service, dumpVolume, d.file())
		}
	}
	return errors.Join(errs...)
}

// databases lists the running containers with the dump label.
func databases(ctx context.Context) ([]database, error) {
	out, err := exec.CommandContext(ctx, "docker", "ps", "--no-trunc", "--filter", "label="+dumpLabel, "--format", //nolint:gosec // fixed command
		`{{.ID}}|{{.Label "com.docker.compose.project"}}|{{.Label "com.docker.compose.service"}}|{{.Label "com.docker.stack.namespace"}}|{{.Label "com.docker.swarm.service.name"}}|{{.Label "`+dumpLabel+`"}}`).Output()
	if err != nil {
		return nil, fmt.Errorf("listing databases: %w", cmdErr(err))
	}
	var dbs []database
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "|")
		if len(f) != 6 {
			continue
		}
		d := database{id: f[0], stack: cmp.Or(f[1], f[3]), service: cmp.Or(f[2], strings.TrimPrefix(f[4], f[3]+"_")), kind: f[5]}
		// Both name the file; compose and swarm allow nothing else.
		if volumeName.MatchString(d.stack) && volumeName.MatchString(d.service) {
			dbs = append(dbs, d)
		}
	}
	slices.SortFunc(dbs, func(a, b database) int { return strings.Compare(a.file(), b.file()) })
	return dbs, nil
}

// dumpDatabase writes a database's dump to dumpVolume. The new one replaces
// the last only once it is complete.
func dumpDatabase(ctx context.Context, d database) error {
	script, ok := dumpCommands[d.kind]
	if !ok {
		return fmt.Errorf("the label %s is %q, not postgres, mariadb or mysql", dumpLabel, d.kind)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	helper := func(stdin io.Reader, script string) *exec.Cmd {
		c := exec.CommandContext(ctx, "docker", "run", "--rm", "-i", "--network", "none", "-v", dumpVolume+":/dumps", //nolint:gosec // validated names, passed as an argument
			snapshot.HelperImage, "sh", "-c", script, "sh", "/dumps/"+d.file())
		c.Stdin = stdin
		return c
	}
	var dumpErr, writeErr bytes.Buffer
	pr, pw := io.Pipe()
	dump := exec.CommandContext(ctx, "docker", "exec", d.id, "sh", "-c", script) //nolint:gosec // a container ID and a fixed script
	dump.Stdout, dump.Stderr = pw, &dumpErr
	// Readable by root only, as the database's own files are.
	write := helper(pr, `umask 077; mkdir -p "$(dirname "$1")" && cat > "$1.part"`)
	write.Stderr = &writeErr
	if err := write.Start(); err != nil {
		return err
	}
	written := make(chan error, 1)
	go func() {
		err := write.Wait()
		_ = pr.CloseWithError(errors.New("the writer is gone")) // or the dump would wait for it forever
		written <- err
	}()
	derr := dump.Run()
	_ = pw.Close() // the writer sees the end
	if werr := <-written; werr != nil {
		return fmt.Errorf("writing the dump: %w: %s", werr, strings.TrimSpace(writeErr.String()))
	}
	if derr != nil {
		return fmt.Errorf("dumping: %w: %s", derr, strings.TrimSpace(dumpErr.String()))
	}
	if out, err := helper(nil, `test -s "$1.part" && mv "$1.part" "$1"`).CombinedOutput(); err != nil {
		return fmt.Errorf("the dump is empty, or can't replace the last one: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// dumpLoop dumps every day at a time of day (the server's) until ctx ends.
func dumpLoop(ctx context.Context, c common, at time.Time, log io.Writer) {
	for {
		t := time.NewTimer(time.Until(nextAt(time.Now(), at)))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		e, err := c.open()
		if err == nil {
			err = e.dump(ctx, nil, log)
		}
		if err == nil || ctx.Err() != nil {
			continue
		}
		fmt.Fprintf(log, "dumps: %v\n", err)
		if e == nil {
			continue
		}
		if n, nerr := e.notifier(); nerr == nil {
			e.emit(n, log, notify.Event{Name: "backup.dump_failed", Severity: notify.Warning,
				Title: "Database dumps failed", Message: err.Error()})
		}
	}
}

// nextAt is the next time of day at after now.
func nextAt(now, at time.Time) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}
