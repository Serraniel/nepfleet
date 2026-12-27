# NepFleet

[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/Serraniel/nepfleet/badge)](https://scorecard.dev/viewer/?uri=github.com/Serraniel/nepfleet)

Manage Linux servers and Docker deployments from one git repository.

- **Git is the source of truth.** Every stack, volume definition, tunnel and host setting lives in a *fleet repository*. Every change is a commit, so you can roll back a single stack or move the whole fleet to a new backend.
- **File-first.** You can do everything by editing files and running `nepfleet apply`. The [web UI](https://github.com/Serraniel/nepfleet-ui) is optional and can connect to several backends at once.
- **Compose and Swarm.** NepFleet runs on single hosts with Compose and on clusters with Docker Swarm. Swarm stacks get rolling updates that roll back by themselves, and data on network shares or pinned to its node ([details](docs/swarm.md)).
- **Batteries included, not reinvented.** NepFleet sets up proven tools for you: Caddy for TLS, Dozzle for logs, Uptime Kuma for uptime, frp for tunnels, and SOPS for secrets.
- **Safe by default.** Every change shows a plan before it is applied. Updates roll back on failed health checks. The API is off until you enable it.

> **Status: early development.**
> - **Works:** Compose stacks end to end (templates, SOPS secrets, plan, health-gated apply with automatic rollback, history, rollback to a commit or the last known-good state) and Swarm stacks. Also the HTTP API with the [web and desktop app](https://github.com/Serraniel/nepfleet-ui), several hosts sharing one fleet repository (each host's NepFleet applies its own stacks), notifications, image updates, and checking, updating and rebooting machines from the app.
> - **Planned:** one server managing other hosts through agents, WireGuard links between backends, replicated Swarm storage, Swarm ingress across nodes, and unattended host updates. See the [roadmap](docs/roadmap.md).

## Quick start

```sh
go install github.com/Serraniel/nepfleet/cmd/nepfleet@latest
nepfleet init ~/fleet && cd ~/fleet    # add your age public key to fleet.yaml
mkdir -p stacks/vault && cat > stacks/vault/stack.yaml <<'YAML'
apiVersion: nepfleet/v1alpha1
kind: Stack
metadata: {name: vault}
spec:
  target: local
  template: {source: official, name: vaultwarden}
  values: {DOMAIN: vault.example.org}
YAML
nepfleet plan                          # what would change (secrets masked)
nepfleet apply                         # health-gated; rolls back if unhealthy
nepfleet history vault && nepfleet rollback vault
```

Or run it as a container: `ghcr.io/serraniel/nepfleet:latest` (`:edge` for the newest build of `main`). See [install](docs/install.md) and [compose.yaml](compose.yaml).

## Repositories

| Repo | Purpose |
|---|---|
| [nepfleet](https://github.com/Serraniel/nepfleet) | Backend, agent and CLI (this repo) |
| [nepfleet-ui](https://github.com/Serraniel/nepfleet-ui) | Optional web frontend for one or more backends |
| [nepfleet-templates](https://github.com/Serraniel/nepfleet-templates) | Official templates for system services and apps |
| [neptide](https://github.com/Serraniel/neptide) | Health-gated image updates for Compose and Swarm, standalone or as NepFleet's update engine |

## Documentation

- [First deployment](docs/first-deployment.md): one host, step by step
- [Roadmap](docs/roadmap.md): every requirement and the issues that deliver it
- [Install](docs/install.md): native or as a container
- [AI agents (MCP)](docs/mcp.md): let Claude Code manage and debug stacks on a server
- [Architecture](docs/architecture.md): components and how they interact
- [Decisions](docs/decisions.md): what we chose and why
- [Fleet repository](docs/spec/fleet-repo.md) and [template format](docs/spec/template.md)
- [Security model](docs/security.md)
- [Swarm: storage, ingress, DNS](docs/swarm.md)
- [Host updates](docs/host-updates.md)
- [Trusted TLS on a home network](docs/home-tls.md)
- [Backups and restore](docs/backups.md)
- [Removing a stack](docs/removing.md): containers, data on request, DNS records, tokens
- [Notifications](docs/notifications.md): Discord, Slack, Telegram, ntfy, webhooks …
- [Mail](docs/mail.md): one SMTP server for every stack
- [Maintenance windows](docs/maintenance.md): Uptime Kuma during applies
- [Sign-on](docs/sign-on.md): one identity provider, clients registered per stack
- [Releases](docs/releases.md) and [supply chain / SBOMs](docs/supply-chain.md)

## License

[AGPL-3.0-or-later](LICENSE). You may use NepFleet commercially. If you distribute a modified version or offer it over a network, you must publish your changes under the same license.
