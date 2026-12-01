# Faultline

Faultline is a local-first Go CLI for running repeatable HTTP scenarios against literal loopback targets. Day 2 supports sequential delivery and an in-memory demo for duplicate events.

## Build and run

Build with Go 1.25 or later on a Unix platform such as macOS or Linux.

```sh
go build -o ./faultline ./cmd/faultline
./faultline --help
./faultline version
./faultline run examples/duplicate-fixed.yaml --dry-run
```

Run without `--dry-run` to send requests. The summary shows attempted deliveries, confirmed HTTP responses, and sanitized per-delivery results. A completed run means every planned delivery produced an HTTP response within the limits. HTTP statuses, including 4xx and 5xx, are observations. To check business state, inspect it separately.

## Try duplicate delivery

Start the buggy and fixed demos in separate terminals.

```sh
./faultline demo --mode buggy --port 8081
./faultline demo --mode fixed --port 8082
```

In another terminal, deliver the same event twice to each backend and inspect its state.

```sh
./faultline run examples/duplicate-buggy.yaml
curl --noproxy '*' http://127.0.0.1:8081/state

./faultline run examples/duplicate-fixed.yaml
curl --noproxy '*' http://127.0.0.1:8082/state
```

After one run against each fresh demo, buggy mode has two orders and fixed mode has one. Both have received two events. Restart the demos to reset state, or stop them with Ctrl+C. The synthetic backend uses memory only and makes no outbound calls.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | Help, version, valid dry-run, completed HTTP execution, or clean demo shutdown. |
| `1` | Scenario or output error, failed delivery, incomplete run after the overall deadline, or demo error. |
| `2` | Invalid CLI usage. |
| `130` | HTTP execution canceled, including by Ctrl+C. |

Summaries go to stdout. Usage, setup, and validation diagnostics go to stderr. Loopback services can still modify external systems. Use an isolated service when testing requests that change state. See [architecture](docs/architecture.md) for limits and delivery semantics.

Licensed under [Apache 2.0](LICENSE).
