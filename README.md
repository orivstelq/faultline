# Faultline

Faultline is a local-first Go CLI for scheduling bounded HTTP deliveries against literal loopback targets and verifying business state with typed assertions.

## Build and run

Build with Go 1.25 or later on a Unix platform such as macOS or Linux. Safe Windows scenario loading is a release blocker.

```sh
go build -o ./faultline ./cmd/faultline
./faultline --help
./faultline version
./faultline run examples/duplicate-fixed.yaml --dry-run
```

Run without `--dry-run` to send requests. The summary separates attempts, response headers received, and fully read responses. HTTP completion describes delivery. The verification verdict describes what the retrieved state shows about the declared assertions.

Delivery plans support up to 32 workers, explicit per-delivery delays, and seeded jitter or shuffling. Reports show planned slots separately from measured client dispatch and completion. A seed reproduces the plan. Observed timing and network order can vary.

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

Use `run <scenario> --format json --report FILE` to write a structured report to stdout and a new file. Use `plan <scenario>` to compute the schedule without opening network connections. Use `replay <scenario> --from FILE` to check the plan against a saved report and run the supplied scenario. See [Structured reports and replay](docs/reporting.md) for the full command syntax and JSON contract.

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

Licensed under [Apache 2.0](LICENSE).
