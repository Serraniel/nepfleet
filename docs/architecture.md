# Architecture

```
   ┌──────── nepfleet-ui: web app, or desktop app with the control daemon ────────┐
   │  web: HTTPS to each server's API · desktop: SSH to each machine, its API     │
   │  through an SSH tunnel                                                       │
   └──────────────┬──────────────────────────────────────┬────────────────────────┘
                  │                                      │
        ┌─────────▼─────────┐                  ┌─────────▼─────────┐
        │ nepfleet serve    │                  │ nepfleet serve    │
        │ host A (Compose)  │                  │ swarm manager     │
        │ its own stacks    │                  │ the swarm's stacks│
        └─────────▲─────────┘                  └─────────▲─────────┘
                  └──────────── fleet repository (git) ──┘
```

## Components

The `nepfleet` binary runs in three roles.

| Role | Runs on | Does |
|---|---|---|
| **CLI** | Your machine, a host, or CI | `init`, `plan`, `apply`, `rollback`, `import`, `template validate`, `remote`, `host` |
| **server** (`nepfleet serve`) | Each host that runs stacks | Syncs the fleet repository, reconciles the stacks whose `target` is this host (or `local`) with its Docker, and serves the optional API |
| **control daemon** | Your desktop, with the desktop app | Reaches your machines over SSH: checks them, sets them up, updates them, and keeps tunnels to their APIs ([remote machines](remote.md)) |

A *backend* is one server. Several hosts share one fleet repository, and each one's server applies only its own stacks.

**Planned:** one server managing several hosts through agents that dial it over mTLS (certificates from a built-in CA, a one-time join token to enrol), and backends linked to each other over WireGuard. Neither is built yet. Today every host runs its own server.

## Reconcile loop

1. The desired state is the `HEAD` commit of the fleet repository. Changes arrive through `git push`, the CLI or the API, and the API writes commits too.
2. The server renders each stack: template plus values plus decrypted secrets, giving the final compose file.
3. The server diffs that against what the agent reports and produces a **plan**.
4. The plan is applied automatically or after confirmation (per stack: `apply: auto | manual`). Image tags are resolved to digests and recorded in the commit.
5. The server waits for health checks. If they fail, it re-applies the previous commit.

Rollback is the same path: choose an older commit for one stack, then plan and apply. Volume *data* is not in git. Migrations that change data take a backup first (see [template spec](spec/template.md#migrations)).

## Connectivity

- **The desktop app** reaches each machine with your SSH keys, through its control daemon. A server's API stays on the machine's loopback, and the daemon tunnels to it over SSH, so no port opens ([remote machines](remote.md)).
- **The web app** talks to a server's API over HTTPS ([API](api.md#tls)).
- **Exposing a home service publicly** uses frp: `nepfleet enable tunnel-server` (`frps`) on a public host behind Caddy, and `nepfleet enable tunnel` (`frpc`) at home.
- **Planned:** WireGuard links between backends (home ↔ cloud), declared in `tunnels/` of the fleet repository, with frp running through them. `nepfleet init` already makes the folder, and nothing reads it yet.

## System stacks

These are installed from the `system` tier of [nepfleet-templates](https://github.com/Serraniel/nepfleet-templates). Each one is opt-in, and each one is a normal stack, so it is versioned and can be rolled back like any app.

| Need | Default | Integration |
|---|---|---|
| TLS ingress | Caddy (`caddy-docker-proxy`, built with DNS-provider modules) | `caddy.*` labels |
| Logs | Dozzle (agent mode on every host) | automatic |
| Uptime | Uptime Kuma + AutoKuma | `kuma.*` labels |
| Dashboard | Homepage | `homepage.*` labels |
| Image updates | [neptide](https://github.com/Serraniel/neptide) (Compose and Swarm, health-gated, with rollback) | `neptide.*` labels; see [decisions](decisions.md#d6-image-updates-neptide) |
| Foreign architectures | `tonistiigi/binfmt` (QEMU) | installed when an image lacks the host's architecture |
| Backups | restic to any rclone remote | `spec.volumes[].backup` |
