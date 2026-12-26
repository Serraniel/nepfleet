# Restore a working state

`nepfleet serve` marks each stack's version that has run for 24 hours without a difference `nepfleet verify` finds. To go back to the newest marked one:

```sh
nepfleet history vaultwarden                 # ✓ ran stably, ▶ runs now
nepfleet rollback --last-good vaultwarden    # restores it, commits, shows the plan and applies it
nepfleet rollback --last-good --all          # every stack of this host that has changed since
nepfleet verify                              # what runs is what the repository says
```

- **What comes back:** the stack's directory as it was: compose file or template version, values, secrets, and the exact image digests from `lock.yaml`. Settings in `fleet.yaml` stay as they are now.
- **Data doesn't:** volumes aren't in Git. If a data migration ran since, the rollback refuses. Go back with `--confirm`, then put back the backup from before the migration with [`nepfleet restore`](backups.md).
- **No marked version yet:** a new stack needs its first 24 stable hours. Until then, pick a commit yourself: `nepfleet rollback vaultwarden <commit>`.
- **Settings:** `nepfleet serve --known-good-after 48h` waits longer, `0` turns marking off. It needs the reconcile loop (`--reconcile`), which is on by default.
- **The marks are git tags**, `good/<stack>/<date>-<commit>`. Delete one with `git tag -d` if a version turned out bad after all.
