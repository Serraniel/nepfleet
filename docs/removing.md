# Removing a stack

```sh
nepfleet remove wiki                      # shows the plan, then asks for the stack's name
nepfleet remove wiki --plan               # only the plan
nepfleet remove wiki --delete-data        # the volumes go too; type the name, or --confirm wiki
```

The app does the same: a stack's page, **Remove stack…**. It shows the plan in a dialog and runs the removal as a job, with the same progress as an apply.

## What it does, in order

1. **Backup:** on by default when one of the stack's volumes is marked `backup: true` (a plain stack's volumes always are). The stack is stopped and its volumes are copied into one archive in `<state>/removed/<stack>-<time>.tar.gz.age`, encrypted to the fleet's age keys like the volume-backup archives. `--no-backup` (the app: untick **Back up first**) skips it. If no backup can be taken (no `age` command on the host), the removal refuses until you skip it.
2. **Containers and networks:** `docker compose down` for the project (`docker stack rm` for a swarm stack). External networks, such as the ingress, stay.
3. **Fleet repository:** `stacks/<name>/` (or `system/<name>/`) is removed in one commit, `chore(<name>): remove the stack`, and nothing else goes into that commit. The directory must have no uncommitted changes.
4. **Data:** the volumes are kept and listed, with the `docker volume rm` line to delete them later. `--delete-data` deletes them, and needs the stack's name typed in.
5. **DNS:** when the host's Caddy keeps the sites' DNS records (`DNS_RECORDS: on`), NepFleet deletes the A and AAAA records of the stack's names at the same DNS provider with Caddy's token. It deletes a record set only if every value is this host's public address, which it asks the same kind of service Caddy asks (icanhazip.com). Records that point elsewhere, names outside `DNS_ZONE`, and names when Caddy doesn't keep records are left and listed, to check by hand.
6. **Monitors and tiles:** Uptime Kuma monitors and Homepage tiles come from the containers' labels. Homepage drops the tiles with the containers. AutoKuma deletes its monitors about a minute after the containers are gone; the removal waits up to two minutes and lists any monitor still there.
7. **Tokens and sign-on:** the stack's own API tokens (`stack:<name>/…`) are revoked. Its client in the fleet's identity provider is deleted, if NepFleet made it and nobody changed its description since.
8. **Working directory:** `<state>/stacks/<name>`, with the rendered files, is deleted.
9. **Report:** what was removed, and what was kept: volumes, the backup's path, DNS records it didn't delete.

Up to the commit, a failure stops the removal: a failed backup starts the stack again, and a failed commit puts the directory back. After the commit the stack is gone from the fleet, and what fails later is listed in the report.

## Refused

- **The stack runs on another host:** remove it there, where its containers and volumes are.
- **Other stacks take values from it** (`from:`): the plan names them. Change those values first.
- **It is the fleet's sign-on provider** (`spec.signOn.provider`): turn sign-on off first.
- **A system stack others need:** Caddy while other stacks on the host have sites, Uptime Kuma while they have monitors. The plan says which; `--force` (the app: **Remove anyway**) removes it.

## Bringing it back

```sh
nepfleet history wiki                     # still lists the removed stack's versions
nepfleet rollback wiki                    # restores the directory from before the removal, commits and applies
nepfleet restore wiki --archive /var/lib/nepfleet/removed/wiki-20261128-150706.tar.gz.age
```

With the volumes kept, the rollback alone finds the data again. After `--delete-data`, the rollback starts the stack with empty volumes, and `nepfleet restore` puts the backup back.
