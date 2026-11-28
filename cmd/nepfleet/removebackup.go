// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Serraniel/neptide/pkg/snapshot"
)

// backupVolumes copies volumes into one archive in dir, laid out as
// volume-backup writes them (backup/volumes/<name>/_data/…), so nepfleet
// restore reads it. With age recipients it is encrypted to them, as the
// fleet's backups are. It returns the archive's path; a failed backup
// leaves no file.
func backupVolumes(ctx context.Context, recipients, vols []string, dir, stack string, log io.Writer) (string, error) {
	if len(vols) == 0 {
		return "", errors.New("no volumes to back up")
	}
	args := []string{"run", "--rm", "--network", "none"}
	for _, v := range vols {
		if !volumeName.MatchString(v) {
			return "", fmt.Errorf("%q is not a volume name", v)
		}
		args = append(args, "-v", v+":/backup/volumes/"+v+"/_data:ro")
	}
	args = append(args, snapshot.HelperImage, "tar", "--numeric-owner", "-czf", "-", "-C", "/", "backup")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s-%s.tar.gz", stack, time.Now().UTC().Format("20060102-150405"))
	if len(recipients) > 0 {
		name += ".age"
	}
	path := filepath.Join(dir, name)
	// Same suffix as the archive: decrypt picks age by it.
	partial := filepath.Join(dir, ".partial-"+name)
	f, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // in the state directory, named here
	if err != nil {
		return "", err
	}
	err = writeArchive(ctx, f, args, recipients)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = checkArchive(partial, vols)
	}
	if err != nil {
		_ = os.Remove(partial)
		return "", err
	}
	if err := os.Rename(partial, path); err != nil {
		_ = os.Remove(partial)
		return "", err
	}
	fmt.Fprintf(log, "%s: %d volume(s) in %s\n", stack, len(vols), path)
	return path, nil
}

// writeArchive runs tar in a helper container with the volumes mounted
// (docker args) and writes its output to f, through age when there are
// recipients.
func writeArchive(ctx context.Context, f *os.File, args, recipients []string) error {
	var tarErr, ageErr bytes.Buffer
	tarCmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // fixed command; volume names are validated
	tarCmd.Stderr = &tarErr
	if len(recipients) == 0 {
		tarCmd.Stdout = f
		if err := tarCmd.Run(); err != nil {
			return fmt.Errorf("archiving the volumes: %w: %s", err, strings.TrimSpace(tarErr.String()))
		}
		return nil
	}
	ageArgs := []string{"--encrypt"}
	for _, r := range recipients {
		ageArgs = append(ageArgs, "--recipient", r)
	}
	ageCmd := exec.CommandContext(ctx, "age", ageArgs...)
	ageCmd.Stdout, ageCmd.Stderr = f, &ageErr
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	tarCmd.Stdout, ageCmd.Stdin = pw, pr
	if err := ageCmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		return fmt.Errorf("age: %w", err)
	}
	terr := tarCmd.Run()
	_ = pw.Close() // age sees the end
	aerr := ageCmd.Wait()
	_ = pr.Close()
	if terr != nil {
		return fmt.Errorf("archiving the volumes: %w: %s", terr, strings.TrimSpace(tarErr.String()))
	}
	if aerr != nil {
		return fmt.Errorf("encrypting the archive: %w: %s", aerr, strings.TrimSpace(ageErr.String()))
	}
	return nil
}

// checkArchive reads the archive back as restore will, when this host has
// the key: every volume must be in it. Without the key (it may live only
// with the operator), only that it isn't empty.
func checkArchive(path string, vols []string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Size() == 0 {
		return errors.New("the archive is empty")
	}
	key := ageKeyFile()
	if strings.HasSuffix(path, ".age") {
		if _, err := os.Stat(key); err != nil {
			return nil
		}
	}
	rc, err := decrypt(path, key, io.Discard)
	if err != nil {
		return fmt.Errorf("reading the archive back: %w", err)
	}
	members, err := archiveVolumes(rc)
	_, _ = io.Copy(io.Discard, rc)
	if cerr := rc.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("reading the archive back: %w", err)
	}
	for _, v := range vols {
		if _, ok := members[v]; !ok {
			return fmt.Errorf("the archive lacks %s (it has %s)", v, strings.Join(slices.Sorted(maps.Keys(members)), ", "))
		}
	}
	return nil
}
