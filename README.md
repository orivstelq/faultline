# Faultline

Faultline is a local-first Go CLI for describing HTTP fault scenarios and future business-state checks. Day 1 validates scenarios and prints a redacted preview without sending any requests.

## Try it

Build with Go 1.25 or later.

```sh
go build -o ./faultline ./cmd/faultline
./faultline --help
./faultline version
./faultline run scenario.yaml --dry-run
```

Save this example as `scenario.yaml`.

```yaml
version: 1
target: http://127.0.0.1:8080
request:
  method: POST
  path: /orders?source=local
  headers:
    Content-Type: application/json
  body: '{"sku":"demo"}'
execution:
  request_count: 2
  concurrency: 1
  initial_delay: 100ms
  between_requests: 250ms
  limits:
    request_timeout: 2s
    overall_timeout: 10s
    max_response_bytes: 65536
state_assertions:
  - key: order.status
    equals: pending
```

The command prints the validated origin, method, execution settings, and counts. It redacts the path, query, all header names and values, and the body. It displays only the number of state assertions declared.

HTTP execution is unavailable. Running without `--dry-run` exits with status 1. State assertions are validated as declarations. See [the architecture document](docs/architecture.md) for schema bounds and the target policy.

Licensed under [Apache 2.0](LICENSE).
