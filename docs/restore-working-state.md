# Restore a working state

`nepfleet serve` marks each stack's version that has run for 24 hours without a difference `nepfleet verify` finds. To go back to the newest marked one:

```sh
nepfleet history vaultwarden                 # ✓ ran stably, ▶ runs now
nepfleet rollback --last-good vaultwarden    # restores it, commits, shows the plan and applies it
nepfleet rollback --last-good --all          # every stack of this host that has changed since
nepfleet verify                              # what runs is what the repository says
```

- **It acts at once:** like `nepfleet apply`, it asks first only for stacks with `apply: manual` and for destructive changes. Other stacks are restored, committed and applied right away, and `--all` does that for each of them. To look first, run `nepfleet history <stack>`, then `git diff <commit> -- <the stack's directory>`. `--no-apply` commits without applying, but the reconcile loop then applies the commit to stacks that aren't manual.
- **What comes back:** the stack's directory as it was: compose file or template version, values, secrets, and the exact image digests from `lock.yaml`. Settings in `fleet.yaml` stay as they are now.
- **Data doesn't:** volumes aren't in Git. If a data migration ran since, the rollback refuses. Go back with `--confirm`, then put back the backup from before the migration with [`nepfleet restore`](backups.md).
- **No marked version yet:** a new stack needs its first 24 stable hours. Until then, pick a commit yourself: `nepfleet rollback vaultwarden <commit>`. `--all` leaves such a stack as it is and names it; it restores the others anyway, then exits 1, so a script sees that not every stack has a version to go back to. Without a commit, it goes back to the version before the newest change. A template move by NepFleet (`chore(<stack>): template a → b`) and the record of its apply count as one change.
- **It stays rolled back:** while the newest change to the stack is the rollback, `nepfleet serve` doesn't move it to a newer template version or revision by itself; a newer version is announced once instead. Your next commit to the stack, such as setting `spec.template.version`, ends that. Images rebuilt under the same tag are still taken (`updates: auto`).
- **Settings:** `nepfleet serve --known-good-after 48h` waits longer, `0` turns marking off. It needs the reconcile loop (`--reconcile`), which is on by default.
- **The marks are git tags**, `good/<stack>/<date>-<commit>`. Delete one with `git tag -d` if a version turned out bad after all.
