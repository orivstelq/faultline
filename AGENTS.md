# Faultline

- Keep the CLI local-first and prefer the Go standard library. Scenario YAML uses a single direct dependency.
- Keep YAML versioned and strict. Bound input before parsing and keep scenario values out of diagnostics and previews.
- Require literal loopback destinations. Any future HTTP executor must enforce that policy at dial time, disable proxies, and reject redirects. See [architecture](docs/architecture.md).
- Format Go changes with `gofmt`. Run `go test ./...`, `go test -race ./...`, `go vet ./...`, and `git diff --check`.
