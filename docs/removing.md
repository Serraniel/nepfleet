# Removing a stack

```sh
nepfleet remove wiki                      # shows the plan, then asks for the stack's name
nepfleet remove wiki --plan               # only the plan
nepfleet remove wiki --delete-data        # the data goes too; type the name, or --confirm wiki
nepfleet remove --cleanup wiki            # finish an earlier removal: what it left on this host
```

The app does the same: a stack's page, **Remove stack…**. It shows the plan in a dialog and runs the removal as a job, with the same progress as an apply.

## What it does, in order

1. **Backup:** on by default when one of the stack's volumes is marked `backup: true` (a plain stack's volumes always are). The stack is stopped and its volumes are copied into one archive in `<state>/removed/<stack>-<time>.tar.gz.age`, encrypted to the fleet's age keys like the volume-backup archives. The plan names volumes the template keeps out of backups. `--no-backup` (the app: untick **Back up first**) skips it. If no backup can be taken (no `age` command on the host), the removal refuses until you skip it.
2. **Containers and networks:** `docker compose down` with the stack's compose file (`docker stack rm` for a swarm stack). External networks, such as the ingress, stay.
3. **Fleet repository:** `stacks/<name>/` (or `system/<name>/`) is removed in one commit, `chore(<name>): remove the stack`, and nothing else goes into that commit. The directory must have no uncommitted changes. The plan warns about files git ignores in it: they are deleted, and no history keeps them.
4. **Data:** kept by default, and listed:
   - **Volumes,** with the `docker volume rm` line to delete them later.
   - **What the working directory holds besides the rendered files,** such as `./config` of a bind mount (Home Assistant's configuration, Audiobookshelf's podcasts, a `./consume` folder). It is **not in the backup**.

   `--delete-data` deletes both, and needs the stack's name typed in; over the API, a token also needs the admin scope. Folders outside the working directory (absolute paths, shared `@paths`) are never touched, and neither is a working directory that is a symbolic link: the removal says so and leaves it.

   NepFleet knows its rendered files from the manifest it writes on every apply (`.nepfleet/manifest.json`). Without one, nothing counts as rendered, so `compose.yaml` and `.env` stay too, with the secrets in `.env`, and the plan lists them as data. Delete them with `--delete-data`, or by hand.
5. **DNS:** when the host's Caddy keeps the sites' DNS records (`DNS_RECORDS: on`), NepFleet deletes the A and AAAA records of the stack's names at the same DNS provider with Caddy's token. It deletes a record set only if every value is this host's public address, which it asks the same kind of service Caddy asks (icanhazip.com), and only the values it checked. First it waits, up to a minute, until Caddy no longer serves the names. A name Caddy still serves after that comes from somewhere else, such as a hand-written site or a container NepFleet didn't label, so its record stays. If Caddy can't be asked, the records are deleted without that check, and the report says so. Names another stack still serves, on this host or another one (two hosts behind one public address share a record), records that point elsewhere, names outside `DNS_ZONE`, and names when Caddy doesn't keep records are left and listed, to check by hand.
6. **Monitors and tiles:** Uptime Kuma monitors and Homepage tiles come from the containers' labels. Homepage drops the tiles with the containers. AutoKuma deletes its monitors about a minute after the containers are gone; the removal waits up to two minutes and lists any monitor still there.
7. **Tokens and sign-on:** the stack's own API tokens (`stack:<name>/…`) are revoked. Its client in the fleet's identity provider is deleted, if NepFleet made it and nobody changed its description since.
8. **Rendered files:** `compose.yaml`, `.env` and the other files NepFleet rendered into `<state>/stacks/<name>` are deleted, and the folder too once nothing else is in it.
9. **Report:** what was removed, and what was kept: volumes, files in the working directory, the backup's path, DNS records it didn't delete.

Up to the commit, a failure stops the removal: a failed backup starts the stack again, and a failed commit puts the directory back. After the commit the stack is gone from the fleet, and what fails later is listed in the report. `nepfleet remove --cleanup <name>` tries those steps again: containers still there (a swarm stack's services too), DNS records, tokens, rendered files, and with `--delete-data` the kept data. It only acts on a name that was a NepFleet stack here, with its removal in the fleet's history or a working directory NepFleet wrote; a Compose project of the same name that NepFleet never ran is refused.

A fleet repository that tracks an upstream (`git push` goes to origin) gets the removal as a local commit: push it, or a server that syncs from origin stops as diverged. The plan says so.

## Refused

- **The stack runs on another host:** remove it there, where its containers and volumes are.
- **Other stacks take values from it** (`from:`): the plan names them. Change those values first.
- **It is the fleet's sign-on provider** (`spec.signOn.provider`): turn sign-on off first.
- **A system stack others need:** Caddy while other stacks on the host have sites, Uptime Kuma while they have monitors. The plan says which; `--force` (the app: **Remove anyway**) removes it.

An apply that started before a removal skips the removed stack instead of bringing it back.

## Bringing it back

```sh
nepfleet history wiki                     # still lists the removed stack's versions
nepfleet rollback wiki                    # restores the directory from before the removal, commits and applies
nepfleet restore wiki --archive /var/lib/nepfleet/removed/wiki-20261128-150706.tar.gz.age
```

With the data kept, the rollback alone finds it again: the volumes, and the files in the working directory. After `--delete-data`, the rollback starts the stack with empty volumes, and `nepfleet restore` puts the backup's volumes back. Files of the working directory are gone then.
