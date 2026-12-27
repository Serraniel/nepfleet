# Soak test

CI proves that a change works for a few minutes on a fresh runner. This proves that a fleet still runs as its repository says a day later, on a real host (#448).

## Setup

A test host (a cheap VPS or a spare machine, never one in use) with NepFleet installed and a fleet repository of at least five templates, including the system stacks `caddy`, `homepage` and `uptime-kuma`. Their domains have to resolve from inside the containers, and their certificates have to be ones Kuma trusts: `verify` reports monitors that stay down, so a test domain only `/etc/hosts` on your desktop knows makes every report unclean. Without a real domain, use names under `.home.arpa`: Caddy gives them certificates from its own CA, and NepFleet has Kuma's monitors of them skip the certificate check. Make them resolve to the host's address in the DNS server the host uses (a router entry, or a dnsmasq with `address=/soak.home.arpa/<host address>`). Containers created afterwards get it. Apply it, then wait until `nepfleet verify` is clean.

## Run

```sh
test/soak/soak.sh ./soak-reports 24h 15m
```

It runs `nepfleet verify --json` every 15 minutes, keeps each report, and writes `summary.txt`. Each report there is `clean`, `DIFFERS` (a stack runs otherwise than the repository says: drift), `UNCHECKED` (no difference found, but some stacks couldn't be compared, for example because a template fetch timed out) or `FAILED` (verify gave no report). Telling them apart needs `jq`; without it, every unclean report counts as `DIFFERS`. It exits 1 if any report found a difference, and 2 if none did but some were incomplete.

During the run, do each of these once, and note the time:

1. Restart the NepFleet server.
2. Reboot the host.
3. Let neptide update a container, or start an update by hand.
4. `nepfleet rollback <stack>` to an earlier commit.

Each one may show a difference in the next report, but a later one must be clean again. A difference that stays is a bug: file it as `type:bug` with its report, and link it from #448.

## For agents

Before you call a fix done, run `nepfleet verify` on the test host and paste the result.
