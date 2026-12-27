# Template format (`nepfleet/v1alpha1`)

A template is a directory:

```
vaultwarden/
├── template.yaml   # this spec
├── compose.yaml    # a normal compose file using ${VARIABLES}
└── files/…         # optional extra files (configs), rendered with the same variables
```

`nepfleet template validate <dir>` checks everything below. Unknown fields are errors. Every compose image must have a pinned tag (never `:latest`) and an entry in `spec.images`.

For autocompletion and validation in your editor, start `template.yaml` with:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/Serraniel/nepfleet/main/schemas/template.schema.json
```

The schema checks the structure. `template validate` also checks the compose file, the image policies and the integration labels, which a schema cannot express.

To start from a compose file you already have:

```sh
nepfleet template generate compose.yaml --name myapp --out templates/
```

It writes `myapp/template.yaml` and `myapp/compose.yaml`, then lists what it guessed and what needs you. Treat the result as a draft: nothing has run it.

- **Variables** become inputs, typed by their name and default.
- **Secrets** are never carried over. Values under names like `*_PASSWORD` become generated secrets, and names like `*_TOKEN` or `API_KEY` become secret inputs. Names that don't look secret stay as they are, so read through the rest.
- **The web UI** is a guess at the likeliest service and port. That port moves to Caddy labels and `spec.web`; other published ports stay and are listed.
- **Volumes** are marked for backup, and names are changed to fit the template's rules.
- **Refused:** services that build their own image, and lowercase variables.
- **Listed for you:** missing tags (`template validate` refuses those), the Docker socket, host paths and privileged services.

`nepfleet template index <root>` prints `index.json`, the catalogue of every template under `root`: metadata, version, images and tracks, integration flags, inputs, volumes, the available migrations and the NepFleet release it needs (`requires`). Frontends use it to list and filter templates and to build the install wizard without reading every `template.yaml`. It refuses to index an invalid template.

```yaml
apiVersion: nepfleet/v1alpha1
kind: Template
metadata:
  name: vaultwarden            # = directory name
  title: Vaultwarden
  description: Bitwarden-compatible password manager.
  tier: app                    # system | app
  category: security
  homepage: https://github.com/dani-garcia/vaultwarden
spec:
  version: 1.0.0               # template version (semver), not the app's
  requires:
    nepfleet: ">=0.4.0"        # the oldest NepFleet that runs it; template validate says when it's needed
  compose: compose.yaml
  images:                      # update policy per image; the tag itself lives only in compose.yaml
    - name: vaultwarden/server
      track: minor             # widest auto-update: patch | minor | major
  supports:                    # integrations this template wires up
    swarm: true                # compose file also works with `docker stack deploy`
    arm64: true
    ingress: true              # caddy.* labels
    monitoring: true           # kuma.* labels (AutoKuma)
    statusPage: false          # ships a stack-local status page
    dashboard: true            # homepage.* labels
    logs: true                 # Dozzle-friendly (logs to stdout)
    autoUpdate: true
    backup: true
    sso: false                 # OIDC wiring
    metrics: false             # nepfleet.metrics.* labels (Prometheus)
  inputs:                      # the wizard
    - name: DOMAIN
      type: hostname           # string|text|secret|hostname|url|email|int|bool|enum|path
      title: Domain
      required: true
    - name: DNS_TOKEN
      type: secret
      description: An API token of your DNS provider.   # shown when help has nothing for the value
      helpFrom: DNS_PROVIDER   # an enum input: its current value picks the text
      help:
        cloudflare: "Zone → Zone → Read and Zone → DNS → Edit, for your zone only."
  generate:                    # created once at install, stored encrypted
    - name: ADMIN_TOKEN
      kind: secret
      length: 48
      encoding: base64url      # base64url | hex | alnum
    - name: ALERTS_TOKEN
      kind: notify-token       # an API token of scope notify: no length or encoding
    - name: ADMIN_PASSWORD_HASH
      kind: bcrypt             # the hash of another value, for apps that take one
      from: ADMIN_TOKEN
  files:                       # rendered into the working directory, mounted as ./config/…
    - { src: files/config.yaml, dest: config/config.yaml }
    - { src: files/settings.yaml, dest: config/settings.yaml, keep: true }   # the app edits it: written only when missing
  volumes:
    - name: data
      backup: true
      shared: false            # true: must follow the service across swarm nodes
  migrations: []               # see below
```

An empty value for an `enum`, `bool`, `int`, `hostname`, `url`, `email` or `gpu` input means unset: the default applies, or a required input is reported as missing. For `string`, `text`, `path`, `device` and `secret`, an empty value clears an optional default.

## NepFleet version

Templates and NepFleet are released separately, so a template source can be ahead of a NepFleet that doesn't update often. `spec.requires.nepfleet` names the oldest NepFleet release that runs the template, as `">=X.Y.Z"`.

- **You don't work it out:** `template validate` knows which release brought each built-in, `template.yaml` field and value of a field with a fixed list (`generate` kinds, input types, …). It fails when the template uses something newer than `requires.nepfleet` says, and tells you the value to set.
- **Only when needed:** a template that uses nothing newer than 0.3 leaves it out, so older releases keep running it. 0.4.0 is the first release that reads `requires`; older ones refuse it as an unknown field. Validate asks for it only when the template needs 0.4.0 or newer anyway.
- **Builds from main:** `edge` and other builds from `main` count as the next release (the minor after the last one), so templates can use what's on `main` before it's released. `go install …@vX.Y.Z` counts as that release.
- **A NepFleet that is too old** doesn't offer the template (`GET /api/v1/templates` lists it under `needsNewer`). It says so once per template version, as an `update.available` notification: "sure 0.2.1 needs NepFleet 0.4.0 or newer; this is 0.3.4. Update NepFleet to get it." The stack's problems show the same line, and so does a plan with `--update-lock` (`template stays at its pin: …`, `templateHeld` in JSON).
- **Stacks stay on their current template version.** NepFleet only looks at the newest template in the source; it doesn't look for an older one in between that it could run. A stack from a git source keeps its pinned commit and keeps taking image updates. A stack from a local path source has no pin to keep: its plan fails with the same line until NepFleet is updated.
- **A newest template that doesn't load or validate** for any other reason is handled the same way, without a notification: the stack stays, keeps taking image updates (git sources), and its problems say why.
- **Unknown fields:** to a release, a template without `requires` that has fields it doesn't know needs a newer NepFleet, and is treated as above. To a build from `main` there is nothing newer: such a template is invalid (a typo), and `template validate` shows the YAML error.

When you add a template feature to NepFleet, give it the next release in the tables of `internal/template/requires.go`; a test fails for built-ins, fields and listed values that have none.

## Web UI

A template with a web UI names its service and port, so a stack can also be published on a LAN port instead of through Caddy (see access modes in [the fleet repository](fleet-repo.md#hosts-and-access-modes)):

```yaml
spec:
  web: {service: jellyfin, port: 8096}
```

### Behind Anubis

A stack can put Anubis in front of the web UI (`botCheck`, see [the fleet repository](fleet-repo.md#checking-visitors-anubis)). Visitors in a browser then solve a check, which the app's own clients can't. List the paths those use, so they skip it:

```yaml
spec:
  web: {service: synapse, port: 8008}
  botCheck:
    allow: ["^/_matrix/", "^/_synapse/client/", "^/\\.well-known/matrix/"]
```

- **What belongs here:** paths for mobile and desktop apps, APIs, federation, WebDAV, git over HTTPS, and webhooks from other services.
- **`service` and `port`** name what Anubis goes in front of, for a template without `spec.web`: an app that mustn't be offered on a LAN port, because it needs its HTTPS domain (Mastodon, Vaultwarden). By default it's `spec.web`.
- **`supported: false`** refuses the check, for apps it would break however the paths are set, such as an API without a web page.
- Paths are Go regular expressions, matched against the request path.

## Sign-on

A template whose app signs in through OpenID Connect declares it, so NepFleet can register a client for each stack in the fleet's identity provider ([sign-on](../sign-on.md)):

```yaml
spec:
  supports: {sso: true}
  oidc:
    redirect: /auth/oidc/callback   # the app's callback path, appended to the stack's URL
    logout: /                       # optional: where the provider may send users after signing out
    scopes: [openid, profile, email, groups]   # optional; default openid profile email
```

Wire the app to the built-ins, whatever the stack's mode (integrated, custom or none):

```yaml
environment:
  OIDC_ENABLED: ${NEPFLEET_OIDC_ENABLED}
  OIDC_ISSUER: ${NEPFLEET_OIDC_ISSUER}
  OIDC_CLIENT_ID: ${NEPFLEET_OIDC_CLIENT_ID}
  OIDC_CLIENT_SECRET: ${NEPFLEET_OIDC_CLIENT_SECRET}
  OIDC_SCOPES: ${NEPFLEET_OIDC_SCOPES}
```

- **Without sign-on** the values are empty and `NEPFLEET_OIDC_ENABLED` is `false`, so the app keeps its own accounts.
- **Paths** start with `/` and may use inputs, such as `/user/oauth2/${OIDC_NAME}/callback`.
- **Validation:** `spec.oidc` needs `supports.sso: true` and a use of `${NEPFLEET_OIDC_CLIENT_ID}`. The built-ins need `spec.oidc`. Scopes must include `openid`.
- **`supports.sso` alone** still means the template has OIDC inputs of its own, which the user fills in.

## Hardware

Devices and GPUs are inputs like any other, so the wizard can offer what the host has and a template still works without them:

```yaml
spec:
  inputs:
    - {name: ZIGBEE_DEVICE, type: device, title: Zigbee/Thread stick}   # e.g. /dev/serial/by-id/usb-…
    - {name: GPU, type: gpu, title: Hardware transcoding, default: none} # none | intel | amd | nvidia
  hardware:
    - {input: ZIGBEE_DEVICE, services: [homeassistant], target: /dev/ttyUSB0}
    - {input: GPU, services: [jellyfin]}
```

When an input has a value, NepFleet adds it to the rendered compose file: a `device` input as `devices: [<host path>:<target>]` (target defaults to the host path), `intel`/`amd` as `/dev/dri`, `nvidia` as a GPU reservation (needs the NVIDIA container toolkit). `none` (or an empty device) adds nothing. `nepfleet new` lists the host's USB serial devices by their stable `/dev/serial/by-id` path and its GPUs; `doctor` reports configured devices and GPUs the host lacks. Device paths may contain letters, digits and `._+@/-` (no `:`, which compose's device syntax splits on). For intel/amd, the host's render group is added by number (`group_add`), so images running as a non-root user can use `/dev/dri`. Devices inherited through a merge key (`<<: *base`) are kept. Swarm cannot map host devices or GPUs: a swarm stack with hardware chosen is refused. A device is bound when the container is created: after a stick is replugged and gets a new device number, re-apply (or restart) the stack so the container sees it again. An NVIDIA GPU is added next to existing `deploy.resources` limits.

## Variables

Inside the compose file and `files/`, you can use the following variables:

- Every `inputs` and `generate` name.
- The builtins:
  - `NEPFLEET_STACK`: the stack name.
  - `NEPFLEET_INGRESS_NETWORK`: the external network Caddy listens on.
  - `TZ`.
  - `NEPFLEET_URL`: where users reach the stack's web UI. It's `https://<DOMAIN>`, or `http://<host>:<port>` for a stack in access mode port. Use it for links (Homepage, Kuma) and for app settings such as a base URL.
  - `NEPFLEET_AGE_RECIPIENTS`: the fleet's age public keys, comma separated. Encrypt backups to these, and the fleet key can read them.
  - `NEPFLEET_NO_BACKUP_VOLUMES`: a regular expression alternation of the Docker volume names (`<stack>_<volume>`) that templates of stacks on the same host mark `backup: false`, such as caches and models. It's `$^` (matches nothing) when there are none, so `/backup/volumes/(${NEPFLEET_NO_BACKUP_VOLUMES})/` is a safe exclude. It's only computed for templates that use it.
  - `NEPFLEET_DOCKER_GID`: the group ID of the host's Docker socket (the socket NepFleet uses), for services that talk to Docker as a non-root user (`user: "65532:${NEPFLEET_DOCKER_GID}"`). It differs between hosts, so templates use this instead of asking. Empty when NepFleet can't see the socket.
  - `NEPFLEET_OIDC_ENABLED` (`true` or `false`), `NEPFLEET_OIDC_ISSUER`, `NEPFLEET_OIDC_CLIENT_ID`, `NEPFLEET_OIDC_CLIENT_SECRET` and `NEPFLEET_OIDC_SCOPES` (space separated): the stack's sign-on, for templates with `spec.oidc` only (see [Sign-on](#sign-on)).
  - `NEPFLEET_API_URL`, `NEPFLEET_API_HOST` (the same without `http://`, for URLs such as shoutrrr's) and `NEPFLEET_API_NETWORK`: NepFleet's API for stacks that talk to it (log alerts, dashboard widgets). Put the services that need it on the network: `networks: {nepfleet-api: {name: ${NEPFLEET_API_NETWORK}, external: true}}`. The server joins this internal network as `nepfleet` when it starts, so the URL is `http://nepfleet:7480` (with the port it listens on). The network reaches only the API, never the outside.
  - `NEPFLEET_SMTP_HOST`, `NEPFLEET_SMTP_PORT`, `NEPFLEET_SMTP_USER`, `NEPFLEET_SMTP_PASSWORD`, `NEPFLEET_SMTP_FROM` and `NEPFLEET_SMTP_TLS` (`starttls`, `tls` or `none`): the fleet's [mail settings](../mail.md). All empty when the fleet has none. Use them as the fallback of the template's own inputs, so a stack's own value wins: `SMTP_HOST: ${SMTP_HOST:-${NEPFLEET_SMTP_HOST}}`. The password is masked like other secrets. `NEPFLEET_SMTP_IMPLICIT_TLS` and `NEPFLEET_SMTP_STARTTLS` give the TLS mode as `true`/`false` switches, for apps that take one per mode; empty without mail settings.

A `generate` entry of `kind: notify-token` is an API token of scope `notify` for the stack (it sends alerts and reads nothing). NepFleet registers it when the stack is applied, named `stack:<stack>/<NAME>`, so it's listed on Access and can be revoked there. It lasts a year. The first apply in its last two months makes a new one and retires the old, as does an apply after it was revoked.

`kind: metrics-token` is the same for scope `metrics`: it reads `GET /metrics` and nothing else, for a Prometheus that scrapes NepFleet (`authorization: {credentials: …}` in its scrape config, rendered from a file template). Since 0.4.0, like notify-token.

A `generate` entry of `kind: bcrypt` is the bcrypt hash of another value, `from`: an input, or a generated value listed above it. It is for apps that take a password hash, such as an htpasswd line or a users file: generate the password as a secret, and its hash next to it (`{name: ADMIN_PASSWORD_HASH, kind: bcrypt, from: ADMIN_PASSWORD}`). It is stored like the others, so files rendered from it stay the same, and made again only when `from` changes. A hash contains `$`; that is fine both in files and as `${NAME}` in `compose.yaml`, as `.env` holds it single-quoted, which Compose takes literally (write no hash into `compose.yaml` itself).

Tools that notify through shoutrrr URLs can send to NepFleet, whose channels then deliver (deduplicated and routed like its own events): `generic://${NEPFLEET_API_HOST}/api/v1/alerts?disabletls=yes&template=json&@Authorization=Bearer%20${NOTIFY_TOKEN}`, with `NOTIFY_TOKEN` a notify-token. The alert's title and message become its rule and detail, and the token names the stack as its source.

The stack's `.env` holds only the builtins its rendered files refer to (as `${VAR}`, `${VAR:-default}` or `$VAR`), so a builtin a newer NepFleet adds changes only the stacks that use it. A compose file that loads `.env` into a container (`env_file: .env`) gets them all.

Using any other `${VAR}` is a validation error, so a typo never silently becomes an empty string. Write `$${VAR}` to get a literal `${VAR}`.

Values are written to the env file single-quoted, so a `$` inside a value (Argon2 or bcrypt hashes, for example) stays literal.

## Integration labels

When the relevant `supports` flag is set, use these labels:

```yaml
labels:
  caddy: ${DOMAIN}
  caddy.reverse_proxy: "{{upstreams 80}}"
  kuma.vaultwarden.http.name: Vaultwarden      # Compose does not interpolate label keys
  kuma.vaultwarden.http.url: https://${DOMAIN}/alive
  homepage.group: Security
  homepage.name: Vaultwarden
  homepage.href: https://${DOMAIN}
```

Write labels on the service as usual. In swarm mode, NepFleet moves them to `deploy.labels`, where Caddy, AutoKuma, Homepage and Prometheus look for them.

**Names without a public certificate:** Caddy certifies IP addresses, `localhost` and names under `.localhost`, `.local` and `.home.arpa` from its own CA, which Uptime Kuma doesn't trust. A monitor of an `https://` URL on such a name would then stay down while the app works. So NepFleet adds `kuma.<id>.http.ignore_tls: "true"` to it. The monitor still checks that the app answers, but not its certificate. A monitor that sets `ignore_tls` itself is left as it is. For stacks already running on such a name, the first apply with this shows the new label in the plan and recreates the service once.

### Metrics

With `supports.metrics: true`, the services that expose Prometheus metrics say where to find them:

```yaml
labels:
  nepfleet.metrics.port: "9090"      # required: a port, or one ${VAR}
  nepfleet.metrics.path: /metrics    # optional, default /metrics
  nepfleet.metrics.scheme: http      # optional: http (default) or https
```

The system Prometheus stack discovers these services through the Docker socket proxy (`docker_sd_configs`, or `dockerswarm_sd_configs` with `role: tasks` on swarm). It keeps only services with `nepfleet.metrics.port` and labels their metrics with the stack and service, taken from the Compose or Stack labels. A service with metrics must be on the ingress network (`name: ${NEPFLEET_INGRESS_NETWORK}`), which validation checks: Prometheus scrapes there, so each container has exactly one address, the same network Caddy uses. Exporters and workers without a web UI join it for that reason too. Validation enforces the same rules as for the other integrations: the flag needs the labels, and the labels need the flag. A service with any `nepfleet.metrics.*` label also needs the port, and unknown keys are refused.

## Setup services

A setup service does one job and exits: it creates the admin from the stack's inputs, seeds a config, registers a runner. Mark it with `restart: "no"` and use the app's image unchanged:

```yaml
services:
  app:
    image: example/app:1.2.3
    healthcheck: {test: ["CMD", "wget", "-qO-", "http://127.0.0.1:8080/health"]}
  setup:
    image: example/app:1.2.3
    restart: "no"
    entrypoint: ["sh", "/setup/setup.sh"]
    depends_on:
      app: { condition: service_healthy }
```

- **Health gate:** apply waits until the other services are healthy and every setup service has exited. Exit code 0 means done. Any other code fails the apply (and rolls it back), and the error shows the setup service's last log lines.
- **No service has to wait for it:** `depends_on` with `condition: service_completed_successfully` still works when another service needs the setup first, but it isn't required. A service that another one waits for this way counts as a setup service too, and its log is shown when it fails.
- **Secrets:** secret values in the log lines are masked before they reach the error and its notifications.
- **Only an explicit `restart: "no"` counts** (or a `service_completed_successfully` dependency). Docker treats an unset `restart` the same way, but stacks often leave it out on services that run for good. Apply would wait for those to exit.
- **Runs on every apply:** compose starts the setup service again each time the stack is applied, so it must be safe to run twice. Check first, then change only what is missing.
- **Time:** the time a setup service runs counts against the apply's wait (`--wait`, 3 minutes by default), together with the other services' start.
- **Swarm:** a setup service runs as a job (`mode: replicated-job`, restarted on failure), and the deploy waits until it completes.

## Migrations

A migration moves an installed stack from one template version to the next. NepFleet chains migrations to find an upgrade path, and it refuses to upgrade when no path exists.

```yaml
migrations:
  - from: ">=1.0.0 <2.0.0"
    to: 2.0.0
    description: Postgres 16 → 17 via dump and restore
    backup: required            # required | recommended | none
    rollback: restore           # restore = restore backup + previous commit; revert = previous commit only
    steps:
      - name: dump
        service: db
        run: [sh, -c, "pg_dump -U postgres -d app > /var/lib/postgresql/data/dump.sql"]
      - name: switch images
        deploy: true            # apply the new compose file
        wait: healthy
        timeout: 30m            # optional: how long the step may take (NepFleet 0.4.0)
      - name: restore
        service: db
        run: [sh, -c, "psql -U postgres -d app -v ON_ERROR_STOP=1 -f /var/lib/postgresql/data/dump.sql"]
```

A new Postgres can't start on an older major version's files, so this needs `PGDATA` to name a folder per version in the volume (`PGDATA: /var/lib/postgresql/data/17`): the new version starts empty beside the old one's data, and the dump is in a place both see. `internal/deploy/migrate_pg_test.go` runs exactly this on real Postgres 16 and 17, including a failed restore going back. `ON_ERROR_STOP` matters: without it, `psql` reports success after a failed statement, so nothing would roll back.

Steps run only inside the stack's own containers. A failed step triggers `rollback`. Your own fleet repository can define migrations for your own templates.

How an upgrade runs:

- **Where it starts:** each apply records the template version in the stack's manifest. A stack last applied before versions were recorded has no starting point: that apply runs no migration and records the version, and if the template has migrations, it asks you to confirm that none is needed.
- **When one is needed:** every migration whose `from` matches on the way to the new version has to run. An upgrade is refused if a migration lies on the way that the stack's version can't reach, or if it goes to another major version with no migrations leading to it. A breaking change takes a new major version, also below 1.0 (0.x → 1.0, 1.x → 2.0): a minor version adds features and needs no migration. Other upgrades just apply. Going to an older version runs no steps and asks for confirmation, as the data stays as the newer version left it; a rollback works this way, with `nepfleet rollback --confirm` where nothing can ask. Upgrading again runs the migrations again, so restore a backup when going back past one.
- **Order:** the data is snapshotted, the old version starts again and passes its health checks, the steps before `deploy: true` run in it, the new version starts and passes its health gate, and the remaining steps run in it. Without a deploy step, the new version starts last.
- **Time:** the new version's health gate waits as long as the apply's `--wait` (3 minutes by default). A step's `timeout`, a Go duration up to 24h such as `30m`, gives it more time when it needs it: on the deploy step, the health wait is the longer of `--wait` and `timeout`, as for a database that loads a dump while it starts. On a run step, it bounds the command, which otherwise has no limit. The plan shows it next to the step. It needs `spec.requires.nepfleet: ">=0.4.0"`.
- **Confirmation:** the plan lists the steps, and it counts as destructive: you confirm by typing the stack's name, or with `--confirm`.
- **On failure:** `rollback: restore` restores the snapshot and the previous version. `rollback: revert` starts the previous version and keeps the data as it is. Volumes kept out of snapshots (`snapshot: false`, `snapshotExclude`) aren't restored, so a migration shouldn't change them.
- **Interrupted:** if NepFleet is killed mid-migration, nothing finishes the rollback. The migration leaves a mark in the stack's working directory (`.nepfleet/migration.json`), so the next plan says that it started and never finished, and that the data may be half migrated. That plan counts as destructive: it applies only when you confirm it, and reconcile doesn't apply it by itself. Confirmed, it runs the migration again on whatever the data is now. So look at the stack first; the copies of its volumes from before the migration may still be there (`docker volume ls --filter label=neptide.snapshot.time`). The mark goes once the data is in a known state: the new version runs, the snapshot has been restored, or the previous version runs again. It stays when the rollback itself fails before that (the failed version can't be stopped, or the snapshot can't be restored), since then the data may really be half migrated. A mark left behind after the new version was recorded doesn't count.
- **Refused:** `backup: required` or `rollback: restore` with snapshots off or nothing to snapshot (the stack is down, or all its volumes are excluded), swarm stacks, and paths of several migrations. Those need each version's own compose file, so apply the first version named in the error, then the next.
