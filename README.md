# Faultline

Faultline is a local-first Go CLI for scheduling bounded HTTP deliveries against literal loopback targets and verifying business state with typed assertions.

## Install or build

On macOS, the recommended v0.1.0 installation method is a local build via Go 1.25 or later. The versioned command becomes available after the repository and the `v0.1.0` tag are public.

```sh
go install github.com/orivstelq/faultline/cmd/faultline@v0.1.0
faultline version
```

Go installs the command in `GOBIN`, or in the `bin` directory of the first `GOPATH` entry when `GOBIN` is unset. Put that directory on your PATH. macOS binary archives remain internal until Developer ID signing and notarization are available.

After publication, Linux and Windows users can verify and extract a matching release archive, then follow the included `QUICKSTART.md`. Windows binaries are unsigned and may be blocked by application controls. See [release verification](docs/release.md).

## Repository checkout

The examples in the rest of this README assume a repository checkout. A Go installation provides only the executable. Build from the repository root with Go 1.25 or later. CI pins its Go version.

```sh
go build -o ./faultline ./cmd/faultline
./faultline version
./faultline help
./faultline plan examples/seeded-delays.yaml
```

On Windows, use `go build -o faultline.exe ./cmd/faultline` and invoke `.\faultline.exe`. The plan command computes the schedule without connecting to the target.

## Try duplicate delivery

Start the buggy and fixed demos in separate terminals.

```sh
./faultline demo --mode buggy --port 8081
./faultline demo --mode fixed --port 8082
```

In another terminal, run both scenarios. Each delivers the same event twice and then checks that `GET /state` reports exactly one order.

```sh
./faultline run examples/duplicate-buggy.yaml
./faultline run examples/duplicate-fixed.yaml
```

On fresh demos, buggy mode reports `FAIL` and exits 3 because it creates two orders. Fixed mode reports `PASS` and exits 0 because it creates one. Both receive two events. Restart the demos to reset state, or stop them with Ctrl+C.

## Try concurrent duplicate delivery

Start `./faultline demo --mode race-buggy --port 8083` or `./faultline demo --mode race-fixed --port 8083`. Use a fresh instance for each scenario so the order count starts at zero.

| Example | Demo mode | Expected verdict |
| --- | --- | --- |
| `examples/sequential-race.yaml` | Either race mode | `PASS` |
| `examples/concurrent-duplicate.yaml` | `race-buggy` | `FAIL` |
| `examples/concurrent-duplicate.yaml` | `race-fixed` | `PASS` |
| `examples/seeded-delays.yaml` | `race-fixed` | `PASS` |
| `examples/reordered-events.yaml` | `race-fixed` | `PASS` |

Run each example with `./faultline run <scenario>`. The concurrent duplicate example uses a demo-only rendezvous to make the check-then-act bug reproducible. It also requires observed client overlap and a dispatch window of at most 200 ms. An unmet condition makes the verdict `INCONCLUSIVE`.

## JSON reports and replay

On Unix, `--report` atomically publishes a new report and refuses to overwrite an existing file. Choose a private existing directory with a physical path and trusted parents. On macOS, `/tmp` is a symlink to `/private/tmp`; `--report` rejects path components containing symlinks. Resolve the temporary directory with `pwd -P` as shown below.

Start a fresh `race-fixed` demo on port 8083 before the initial run and restart it before replay to reset state.

```sh
report_dir=$(mktemp -d "${TMPDIR:-/tmp}/faultline-reports.XXXXXXXX")
report_dir=$(cd "$report_dir" && pwd -P)
./faultline run examples/seeded-delays.yaml --format json --report "$report_dir/run.json"
./faultline replay examples/seeded-delays.yaml --from "$report_dir/run.json"
./faultline ui --report "$report_dir/run.json"
```

On Windows, atomic `--report` publication is unavailable. Capture `--format json` stdout as UTF-8 without a byte order mark to a fresh file in a private directory. Shell redirection has its own overwrite behavior. The replayed schedule is reproducible. Server behavior, network arrival order, and observed timing can vary. [Report contract](docs/reporting.md)

## Inspect a report locally

```sh
./faultline ui [--report FILE] [--port PORT] [--open]
```

Open the printed `http://127.0.0.1:PORT/` address, then choose or drop a Faultline JSON report. To load a report at launch, use `./faultline ui --report run.json`. The default port is 0, which asks the OS to choose an available port. Pass `--open` to request browser launch. Press Ctrl+C to stop.

The inspector shows execution and verification separately, with an interactive timeline of **client** observations, a delivery table, assertion results, the plan, and copyable JSON. Use arrow keys to move between tabs and between timeline intervals. The browser can validate reports up to 2 MiB. It can only read a startup report that you explicitly supplied and validate the files you select. The UI stays on loopback, makes no external requests, and cannot run or replay a scenario.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | Completed delivery with `PASS` or `NOT_EVALUATED`. Also help, version, valid dry-run or plan, and clean demo or inspector shutdown. |
| `1` | Inconclusive verification, runtime or output failure, or invalid scenario or report. |
| `2` | Invalid CLI usage. |
| `3` | Verification `FAIL` from a delivery status or state assertion mismatch. |
| `130` | Delivery or verification canceled, including by Ctrl+C. |

Summaries go to stdout. Usage, setup, and validation diagnostics go to stderr. Loopback services can still modify external systems. Use an isolated service when testing requests that change state. See [architecture](docs/architecture.md) for limits and delivery semantics.

## Platforms and CI

Release candidates target Linux and macOS on amd64 and arm64, and Windows on amd64. Native verification is required before advertising support for a target. Windows loading is restricted to regular files on local drive volumes and refuses reparse points. Windows report publication with `--report` is disabled pending an ACL-safe implementation. Other targets are outside the release matrix.

Pull requests and changes to main run formatting, module verification, vet, native tests, supported race tests, builds, smoke tests, and vulnerability scanning. Standard hosted runners use the private repository's Actions allowance. Availability and usage depend on the account and runner. See [contributing](CONTRIBUTING.md) and [release verification](docs/release.md).

Reports are unauthenticated data. Local services can call external systems or change real state. Keep the inspector on loopback and run scenarios against isolated services you control. [Security policy](SECURITY.md)

Licensed under [Apache 2.0](LICENSE).
