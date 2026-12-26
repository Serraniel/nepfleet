# NepFleet, for agents

- **The model:** the fleet repository (Git) says what should run, Docker says what does, and NepFleet reconciles in one direction ([D14](docs/decisions.md)). Don't add state of NepFleet's own that can go stale.
- **Before you call a fix done,** run `nepfleet verify` on the test host and paste its result. Green unit tests don't show that a fleet still runs as its repository says. Without a test host, say so, and run the scripts in `test/integration/` that cover the change against a real Docker daemon.
- **For changes to apply, reconcile, rollback or updates,** also run the [soak test](test/soak/README.md), or say in the PR that it still has to run.
- **Checks:** `go test ./...` and `golangci-lint run`. Tests that need Docker skip or fail without it.
- **API changes:** `internal/api/openapi.yaml` has to match the routes and types; a test compares them.
- **PR titles** follow Conventional Commits, because they become the changelog. See [CONTRIBUTING.md](CONTRIBUTING.md).
