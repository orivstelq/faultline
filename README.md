# Faultline

Faultline is a local-first Go CLI for running repeatable HTTP scenarios against literal loopback targets and verifying business state with typed assertions.

## Build and run

Build with Go 1.25 or later on a Unix platform such as macOS or Linux. Safe Windows scenario loading is a release blocker.

```sh
go build -o ./faultline ./cmd/faultline
./faultline --help
./faultline version
./faultline run examples/duplicate-fixed.yaml --dry-run
```

Run without `--dry-run` to send requests. The summary separates attempts, response headers received, and fully read responses. HTTP completion describes delivery. The verification verdict describes what the retrieved state shows about the declared assertions.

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

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | Completed delivery with `PASS` or `NOT_EVALUATED`. Also help, version, valid dry-run, and clean demo shutdown. |
| `1` | Inconclusive verification, runtime failure, or invalid scenario. |
| `2` | Invalid CLI usage. |
| `3` | Verification `FAIL` based on valid evidence. |
| `130` | Delivery or verification canceled, including by Ctrl+C. |

Summaries go to stdout. Usage, setup, and validation diagnostics go to stderr. Loopback services can still modify external systems. Use an isolated service when testing requests that change state. See [architecture](docs/architecture.md) for limits and delivery semantics.

Licensed under [Apache 2.0](LICENSE).
