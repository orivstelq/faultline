<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./site/assets/wordmark-light.svg">
  <source media="(prefers-color-scheme: light)" srcset="./site/assets/wordmark-dark.svg">
  <img src="./site/assets/wordmark-dark.svg" alt="Faultline" width="176">
</picture>

Faultline is a local-first Go CLI for scheduling bounded HTTP deliveries against literal loopback targets and verifying business state with typed assertions.

## macOS source installation

Use Go 1.25 or later.

```sh
go install github.com/orivstelq/faultline/cmd/faultline@v0.1.0
faultline version
```

Put `GOBIN` on PATH, or the `bin` directory of the first `GOPATH` entry when `GOBIN` is unset. The Go installation contains the executable. The [repository checkout guide](docs/quickstart.md#repository-checkout) covers building and running the examples from source. macOS standalone archives are excluded pending Developer ID signing and notarization.

## Standalone downloads

[Faultline v0.1.0](https://github.com/orivstelq/faultline/releases/tag/v0.1.0) provides standalone archives for these platforms.

| Platform | Download |
| --- | --- |
| Linux AMD64 | [tar.gz](https://github.com/orivstelq/faultline/releases/download/v0.1.0/faultline_0.1.0_linux_amd64.tar.gz) |
| Linux ARM64 | [tar.gz](https://github.com/orivstelq/faultline/releases/download/v0.1.0/faultline_0.1.0_linux_arm64.tar.gz) |
| Windows AMD64 | [ZIP](https://github.com/orivstelq/faultline/releases/download/v0.1.0/faultline_0.1.0_windows_amd64.zip) |

Follow [release verification](docs/release.md#verify-and-use-a-standalone-archive) before extracting. Archives include the executable, examples, and a [standalone quickstart](docs/standalone-quickstart.md). Windows binaries are unsigned and may be blocked by application controls. Atomic `--report` is unavailable on Windows.

## Try duplicate delivery

Start the bundled backend in one terminal.

```sh
faultline demo --mode fixed --port 8082
```

From a repository checkout or extracted archive, run the [duplicate delivery scenario](examples/duplicate-fixed.yaml) in a second terminal. For a Go-only installation, save the scenario as `examples/duplicate-fixed.yaml` first.

```sh
faultline run examples/duplicate-fixed.yaml
```

Use `./faultline` or `.\faultline.exe` when running the executable from the current directory. On a fresh demo, Faultline delivers the event twice, verifies that exactly one order exists, and reports `PASS` with exit code 0. Stop the demo with Ctrl+C.

## Documentation and security

- [Quickstart](docs/quickstart.md) covers concurrent duplicate delivery and the bundled examples.
- [CLI](docs/cli.md), [architecture](docs/architecture.md), and [reports, replay, and inspector](docs/reporting.md) describe the command and data contracts.
- [Security policy](SECURITY.md) covers reporting and trust boundaries. Faultline connects only to literal loopback addresses. Use an isolated service you control, since local services can reach external systems or change real state. Reports are unauthenticated.

[Contributing](CONTRIBUTING.md) · [Apache License 2.0](LICENSE)
