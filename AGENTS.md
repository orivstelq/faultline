# Faultline

- Keep the CLI local-first and prefer the Go standard library. Scenario YAML uses a single direct dependency.
- Keep YAML versioned and strict. Bound input before parsing and keep scenario values out of diagnostics and previews.
- Require literal loopback destinations. Enforce that policy at dial time, disable proxies, and reject redirects. See [architecture](docs/architecture.md).
- Keep verification GETs on the delivery origin and within the original run deadline. Report verdicts and counts without exposing evidence values.
- Keep execution plans bounded and reproducible. Join all dispatch workers before verification and label timing observations as client-side.
- Follow [DESIGN.md](DESIGN.md) for inspector changes.
- Format Go changes with `gofmt`. Run `go test ./...`, `go test -race ./...`, `go vet ./...`, and `git diff --check`.
