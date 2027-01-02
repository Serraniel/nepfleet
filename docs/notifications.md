# Notifications

NepFleet sends events to any number of channels. Channels are configured as [shoutrrr](https://github.com/nicholas-fedor/shoutrrr) URLs, so Discord, Slack, Telegram, Matrix, Microsoft Teams, ntfy, Gotify, Pushover, e-mail and generic webhooks all work without NepFleet-specific code.

```yaml
# fleet.yaml
spec:
  notifications:
    channels:
      discord: { urlSecret: DISCORD_URL }                       # discord://TOKEN@WEBHOOK_ID
      phone:   { url: "ntfy://ntfy.example.org/nepfleet" }      # no secret in it
      ci:      { urlSecret: CI_HOOK_URL, format: json }
    routes:
      - channels: [discord]
        events: ["*"]
        minSeverity: warning
      - channels: [phone]
        events: [apply.rolled_back, container.crash_loop, container.oom]
      - channels: [ci]
        events: [apply.*]
        stacks: [forgejo, registry]
```

Channel URLs usually contain tokens. Store them in `fleet.secret.yaml`, which is encrypted with SOPS, with `nepfleet secret set --global DISCORD_URL`, and refer to them with `urlSecret`. Write `url` directly only when the URL holds no secret.

- **Without routes,** every event goes to every channel.
- **Patterns in `events`:** `*`, an exact name, or `apply.*` for a whole group.
- **`nepfleet notify test <channel>`** sends a test message.
- **Errors never show a channel's URL,** and a failing channel never blocks an apply.

The [events table](#events) says which events are sent today. The others follow with their features.

## From the app

The app's Notifications page adds and removes channels. It stores a channel's URL encrypted as the fleet secret `NOTIFY_<NAME>`, writes the channel to `fleet.yaml` with a route of events at the chosen severity and above, and commits both (`PUT`/`DELETE /api/v1/notifications/channels/{name}`, admin). Send a test message afterwards to check it arrives. Routes edited by hand in `fleet.yaml` stay as they are.

Each channel's last send attempt is kept in `<state>/notify/deliveries.json`: when, whether it went out, and why not, without URLs. Every send counts, test messages included. The app shows it next to the channel.

## Events

| Event | Severity | Sent |
|---|---|---|
| `apply.succeeded` / `apply.failed` / `apply.rolled_back` | info / error / warning | yes |
| `apply.pending` | warning | yes |
| `update.available` / `update.applied` | info | yes |
| `backup.dump_failed` | warning | yes |
| `update.waiting` (an update that would apply by itself waits for the update window, or for the stack's folder to be committed; once per change) | info | yes |
| `container.crashed` / `container.crash_loop` (3 crashes in 10 minutes) | warning / error | yes, by `watch` |
| `container.oom` / `container.unhealthy` | error / warning | yes, by `watch` |
| `container.recovered` (ran 10 minutes after a crash, crash loop or OOM kill) / `container.healthy` (passes its health check after `container.unhealthy`) | info | yes, by `watch` |
| `egress.denied` (a stack in egress mode enforce was refused connections) | warning | yes, by `watch` |
| `task.failed` (a [scheduled task](tasks.md) exited with an error, timed out, or found no container) | warning | yes, by `serve` and `task run` |
| `host.security_problem` | warning | yes, by `doctor --security --notify` |
| `security.vulnerable_image` | warning | yes, by `sbom --advisories --notify` |
| `key.backup` (the age key was downloaded through the API) | warning | yes |
| `alert.<source>` (from another tool, e.g. Dozzle) | warning | yes |
| `host.unreachable` / `host.reachable` (after `host.unreachable`) / `node.drained` | error / info / info | yes, by `watch` |
| `host.update_pending` / `host.reboot_required` | info / warning | yes, by `watch` with `spec.updates.host` on |
| `update.beyond_track` (a new major version, needs a template change) | info | not yet |
| `backup.failed` / `restore.completed` | error / info | not yet |
| `host.update_failed` | error | not yet: unattended host updates aren't built |
| `security.login_failed_repeatedly` / `security.token_created` | warning / info | not yet |

Discord, Slack, Teams, ntfy and Telegram receive the title and a colour or priority for the severity. The message ends with the stack and host. For applies, it also lists what changed (`changed compose.yaml, changed image nginx:1.29`, …). With `notifications.uiURL` set, for example `uiURL: https://nepfleet.example.org`, messages about a stack link to `<uiURL>/stacks/<name>`. Signed webhooks get the link as `url`.

## Signed JSON webhooks

A `generic` webhook with `format: json` receives the event as JSON. Add `signingSecret` to have it signed, so the receiver can check that the event came from NepFleet and wasn't changed:

```yaml
    channels:
      ci: { urlSecret: CI_HOOK_URL, format: json, signingSecret: CI_HOOK_KEY }   # both keys in fleet.secret.yaml
```

The request is a `POST` with the body `{"event", "severity", "stack", "host", "subject", "title", "message", "url", "time"}` (`stack`, `host`, `subject` and `url` only when set) and these headers:

- `X-NepFleet-Event`: the event name.
- `X-NepFleet-Timestamp`: Unix seconds.
- `X-NepFleet-Signature: sha256=<hex>`: the HMAC-SHA256 of `<timestamp>.<body>`, keyed with the signing secret.

To verify, recompute the HMAC over the raw body, compare it in constant time, and reject timestamps more than a few minutes old to stop replays. In Python:

```python
expected = "sha256=" + hmac.new(key, f"{ts}.".encode() + body, hashlib.sha256).hexdigest()
ok = hmac.compare_digest(expected, request.headers["X-NepFleet-Signature"]) and abs(time.time() - int(ts)) < 300
```

## Dedup and quiet hours

```yaml
spec:
  notifications:
    dedupWindow: 1h        # the same event at most once per hour
    quietHours:
      from: "22:00"
      to: "07:00"
      timezone: Europe/Berlin   # default: the host's
```

- **The same event** means the same name, stack, host and title, so two different containers crashing are two events.
- **Quiet hours** hold `info` events back. Warnings and errors always go out at once.
- **The digest** lists what was held, per channel. It goes out with the next event after quiet hours end, or within a minute if `nepfleet watch` is running.
- **The [event feed](#event-feed) has everything:** this only limits messages to channels. A digest that fails to send isn't retried, but its events stay in the feed.
- **Off by default,** and `nepfleet notify test` ignores both.
- **If the state can't be read,** in `<state>/notify`, events go out: too many messages beat a missed one.

## Event feed

Every event is also recorded on the host, in `<state>/events/events.jsonl`, whether or not channels are configured. The last 1000 stay, and clients catch up with [`GET /api/v1/events`](api.md). The file is owner-only, because messages can hold a container's last log lines. Those lines can contain whatever an app logs, including secrets, so the read scope to this feed is worth treating like access to the logs.

## Container problems

`nepfleet watch` follows Docker's events on a host and reports OOM kills, crashes, crash loops and failed health checks. Each message names the stack and includes the container's last log lines.

- **Not crashes:** stops that were asked for, by `docker stop`, an apply or a restart (a kill event first, or exit codes 0 and 143).
- **No floods:** each kind of problem is sent at most once per container per 30 minutes.
- **Recoveries:** a reported problem gets a matching `info` event when it is over. `container.healthy` follows `container.unhealthy` when the health check passes again. `container.recovered` follows `container.crashed`, `container.crash_loop` or `container.oom` once the container has kept running for 10 minutes. A crash in those 10 minutes starts the wait again.
- **Only after a reported problem:** a container that starts healthy sends nothing. A problem the 30-minute limit held back gets no recovery either. The limit never holds back a recovery.
- **Pairing:** container events carry `subject`, the container's name. A recovery has the same `stack`, `host` and `subject` as its problem, so clients pair them by those and the event names. Titles differ: `web-1 is unhealthy`, then `web-1 is healthy again`.
- **How to run it:** as a service next to Docker, for example a systemd unit or the NepFleet container. Run it on every host whose containers you want watched.

- **Refused connections:** every 10 minutes, `watch` also reads the logs of stacks in egress mode `enforce`, and reports what they were refused, by name where it saw the lookup (`egress.denied`). The title is the same each time, so dedup holds back repeats until the window passes. `nepfleet egress suggest <stack>` lists everything.

## Host problems

`nepfleet watch` also checks the fleet's machines once a minute. The fleet does this itself, so the app doesn't need to be connected.

- **Other hosts:** the hosts in `hosts/` and the stacks' targets, at their `address`. A host counts as up when it answers on its SSH port, 22. A refused connection counts as an answer, since the machine is up. After 3 missed checks in a row, it is `host.unreachable`.
- **Swarm nodes:** on a Swarm manager, a node that is not `Ready` for 2 checks is `host.unreachable`. A node newly set to `Drain` is `node.drained`. Swarm nodes are left out of the SSH check.
- **One `watch` is enough:** `watch` on a single host checks all the others. It doesn't have to run on every host. Each host running it reports what it sees, because it can't tell whether another one runs `watch` too. So with `watch` on several hosts, an outage can go out once from each of them. A duplicate beats a missed outage.
- **This host:** `watch` finds itself among the fleet's hosts by its name (`NEPFLEET_HOST`, `--host` or the machine's name), else by an address that is this machine's. In a single-host fleet, that one host is it. A host at one of this machine's addresses is never checked. When it can't tell which host it is, it checks no other host and says so on its output. Set `NEPFLEET_HOST` then. The NepFleet container's `.env` sets it.
- **Recovery:** `host.reachable` follows a reported `host.unreachable` when the host answers again.
- **No floods:** `host.unreachable` goes out at most once per host per 30 minutes. A flapping host's outage is held back, and so is its end. If the host is still down once the 30 minutes are over, it is reported then.
- **Pairing:** host events carry `subject`, the name of the host they are about. `host` is the machine that saw it. Pair a recovery with its problem by fleet and `subject`. Leave `host` out of the match, since several machines may report the same host.
- **OS updates of this host:** with `spec.updates.host: notify` or `auto` in `fleet.yaml`, `watch` checks the host's packages every 6 hours, [as the app does](host-updates.md#checking-for-pending-updates), and installs nothing. Pending updates send `host.update_pending` and a required reboot sends `host.reboot_required`, each once until they are gone. In the NepFleet container, the OS is the container's, so this check is skipped there. Run `watch` on the host for it.

Uptime alerts stay in Uptime Kuma, which has its own notification integrations. NepFleet does not duplicate them.

## Alerts from other tools

Tools such as Dozzle find problems NepFleet can't see, like a log line that says `panic`. They send them to `POST /api/v1/alerts` on `nepfleet serve`, and NepFleet records them in the event feed and sends them to the channels, with the same dedup and quiet hours as its own events. The same alert (source, rule and container) goes out at most once a minute; the next one after that says how many were held back. NepFleet's log line for an alert names only the source and token, never the rule or the line, so a tool watching NepFleet's log can't alert on its own alerts:

```sh
nepfleet token create --name dozzle --scope notify --expires 365d
```

```json
{"source": "dozzle", "rule": "panic", "container": "web-app-1", "host": "nas", "detail": "panic: runtime error"}
```

- **A `notify` token** only sends alerts, and reads nothing. Give it to the tool, not a `read` token.
- **The stack** comes from the container's compose name (`<stack>-<service>-<n>`).
- **Dedup:** the same rule on the same container is one event, whatever the line says. A flood of matches is one message per dedup window.
- **Severity:** a warning, so quiet hours don't hold it.
- **Text** is cut to 120 characters per field and 2000 for the detail, without control characters.
- **The `dozzle` template** sends its alerts here when given the API's address and the token.
