# Backups

`nepfleet enable backups` adds the `volume-backup` system stack on a host, using [docker-volume-backup](https://offen.github.io/docker-volume-backup/):

- **What is backed up:** every Docker volume on the host, except volumes a template marks `backup: false` (caches, models). Those are left out by name, plus anything your `EXCLUDE_REGEXP` matches.
- **Encryption:** archives are encrypted to the fleet's age keys from `fleet.yaml`, so only the fleet key can read them.
- **Where to:** a local folder, and optionally an SSH/SFTP target such as a Hetzner Storage Box, kept for `RETENTION_DAYS`.
- **Consistent databases:** services labelled `docker-volume-backup.stop-during-backup: "true"` are stopped for the copy, which the templates do for their databases.

- **Dumps besides the copies:** NepFleet writes a logical dump of every database whose service has the label `nepfleet.dump: postgres`, `mariadb` or `mysql` to the volume `nepfleet-dumps`, as `<stack>/<service>.sql`, so the next backup has it too. Unlike the volume copy, a dump also loads into a newer major version. The dump runs while the database is up.
  - `nepfleet serve` does it daily at 02:30, half an hour before the default backup; `--dump-at` sets another time, in the server's time zone. `nepfleet dump [stack...]` does it now.
  - A dump that fails leaves the last one in place and sends `backup.dump_failed`.
  - Only the newest dump is kept there; older ones are in the archives.
  - Without a root password, MariaDB and MySQL dump only the image's own database.

Run one per host: `nepfleet enable backups backup-nas --target nas`.

## Restore

```sh
nepfleet restore immich --list                          # the archives in the backup folder, newest first
nepfleet restore immich --archive backup-2026-11-06T03-00-00.tar.gz.age
nepfleet restore immich --archive /srv/backups/backup-2026-11-06T03-00-00.tar.gz.age
nepfleet restore immich --archive … --volume db        # only the database volume
```

`--archive` takes a file, or a name from `--list`, which is then read from the backup folder of this host's volume-backup stack.

1. **Read the archive:** it is decrypted with the `age` CLI (needed on the host) and the key sops uses (`--identity` for another one).
   - NepFleet lists the stack's volumes in it: the volumes compose created for the stack's project, found by their labels rather than by name, so stack `app` never touches stack `app_x`.
   - External volumes and bind mounts aren't covered.
   - An unknown `--volume` key is an error. Nothing changes during this step.
2. **Confirm:** type the stack name, or pass `--yes`.
3. **Stop and check:** the stack is stopped if it was running. The restore is refused while containers outside the stack still use one of the volumes.
4. **Keep a safety copy:** each volume's current content is copied to `<volume>-before-restore-<time>`, a new volume labelled `nepfleet.restore.of=<volume>`, so a restore never loses data.
5. **Restore:** each volume is emptied, and the archive's copy is extracted with owners, permissions and links kept.
6. **Start again:** only if the stack was running before.

If a step fails or you press Ctrl-C, the stack stays stopped and NepFleet names the volumes already restored and the safety copies. Once the stack works, remove the copies with the `docker volume rm …` line NepFleet prints.

The archive a [removal](removing.md) takes before it removes a stack restores the same way, once `nepfleet rollback` has brought the stack back.

### Loading a dump

By hand for now, into an empty database (a new volume), with the app stopped:

```sh
docker run --rm -v nepfleet-dumps:/dumps:ro alpine cat /dumps/forgejo/db.sql | docker exec -i forgejo-db-1 psql -U forgejo -d postgres
docker run --rm -v nepfleet-dumps:/dumps:ro alpine cat /dumps/bookstack/db.sql | docker exec -i bookstack-db-1 sh -c 'mariadb -u root -p"$MARIADB_ROOT_PASSWORD"'
```

Postgres says that the user exists already; that is expected. The dump sets the passwords it was taken with.

Restore runs on the host where the stack's volumes are. The app can do it too (a stack's page, **Restore from a backup**): it lists the archives of the host's volume-backup folder, asks for the stack's name, and runs the same steps as a job. Swarm stacks aren't supported yet: scale the service to 0 and restore on the node that holds the volume.
