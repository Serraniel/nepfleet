# Scheduled tasks

A stack can have commands that run in one of its services on a schedule, such as a nightly file scan or a cleanup script. `nepfleet serve` runs them on the host the stack runs on.

```yaml
# stacks/cloud/stack.yaml
spec:
  target: nas
  tasks:
    - name: files-scan
      service: app
      command: ["php", "occ", "files:scan", "--all"]
      at: "03:00"                  # daily at 03:00
      timezone: Europe/Berlin      # optional; the host's time zone otherwise
    - name: cleanup
      service: app
      command: ["sh", "-c", "find /tmp -mtime +7 -delete"]
      every: 6h
      timeout: 10m                 # optional; 1h by default
    - name: weekly-report
      service: app
      command: ["/app/report"]
      at: "06:30"
      days: [mon]                  # with at: only on these days
```

- **When:** `at` is a time of day, on every day or on the `days` given (`mon` … `sun`). `every` is a duration of at least `5m`, counted from the last run. Each task sets one of the two.
- **What runs:** the command as a list, without a shell, through `docker exec` in a running container of the service. For pipes or `$VARIABLES`, run a shell: `["sh", "-c", "…"]`.
- **Missed runs:** a run that fell while `serve` was down runs once it's back, once, not for every time it missed. A task that never ran counts from when `serve` started, so a restart doesn't run everything at once.
- **Timeout:** a run that takes longer than `timeout` is stopped and counts as failed. NepFleet stops its `docker exec`. A program in the container that ignores that can keep running, so a long task should have its own time limit too.
- **Failures:** a run that exits with anything but 0, times out, or finds no running container sends `task.failed` to the fleet's notification channels, with the end of its output.
- **Only compose stacks** have tasks for now.

## By hand

```sh
nepfleet task list cloud              # each task's schedule and last run
nepfleet task run cloud files-scan    # run it now; prints its output
```

Each task's last run is kept in `<state>/tasks/<stack>/<task>.json`: when it started, how long it took, whether it worked, its exit code and the end of its output.
