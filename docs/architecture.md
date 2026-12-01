# Faultline architecture

`cmd/faultline` handles Ctrl+C and termination notifications. Platform shutdown may still interrupt cleanup. `internal/cli` handles arguments and output. `internal/report` defines the redacted JSON contract and report I/O. `internal/scenario` loads and validates YAML, `internal/execute` sends bounded HTTP requests, and `internal/demo` serves an isolated in-memory order backend. YAML is the only direct dependency.

Scenario and report readers bound data independently of file size. Unix opens nonblocking and checks that the handle matches the regular file inspected before opening. Symlinks to regular files are supported on Unix. Windows amd64 resolves a local drive volume, then opens the relative path against its handle while refusing reparses. It checks the opened disk handle and rejects directories, DOS devices, alternate streams, UNC paths, namespace paths, and raw parent components (`..`). Use an absolute path for a file in a parent directory. Windows native runtime checks are a release gate. Other non-Unix targets fail closed.

## Scenario version 1

One YAML mapping is allowed per file, up to 256 KiB and 16 nesting levels below the root. Unknown fields, duplicate keys, aliases, anchors, merge keys, and explicit YAML type tags are rejected. Explicit null is supported only in assertion values. Use unquoted decimal integers for counts and limits. Use strings for durations, header values, and bodies.

| Field | Rule |
| --- | --- |
| `version` | Required integer, `1`. |
| `target` | Required HTTP(S) origin with a literal loopback address and an optional port and trailing slash. |
| `request.method` | Required. One of GET, HEAD, POST, PUT, PATCH, DELETE, or OPTIONS. |
| `request.path` | Required. Starts with a single slash and may contain a query. It must be possible to send the path and query verbatim. Use percent escapes where appropriate. Fragments and backslashes are rejected. |
| `request.headers` | Optional mapping of HTTP header names to strings. Names must be unique case-insensitively. Host, framing, hop-by-hop, and proxy headers are reserved. |
| `request.expected_statuses` | Optional nonempty list of unique final HTTP status codes from 200 to 599, excluding rejected redirects. Each delivery with a confirmed response must match one of the codes. |
| `request.body` | Optional string, including an empty string. Use a block scalar or quote structured content. |
| `request.event_bodies` | Optional list of strings, mutually exclusive with `body`. It must have exactly `request_count` entries. |
| `execution.request_count` | Required, 1–1000. Repeats `body` this many times or sends each listed body exactly once. |
| `execution.concurrency` | Required, 1–32 and at most `request_count`. |
| `execution.initial_delay`, `execution.between_requests` | Optional, 0–30s each, default 0s. The latter is a pause after each completed batch that has a successor. At width 1 it is the original between-request pause. |
| `execution.schedule.order`, `execution.schedule.seed` | Order defaults to `listed`. `shuffle` requires at least two listed bodies. An unsigned decimal seed is required for shuffle or jitter and accepted only with at least one of them. |
| `execution.schedule.delays`, `execution.schedule.max_jitter` | Optional and mutually exclusive. Explicit delays need exactly `request_count` entries in planned slot order. Jitter draws each delay from 0 through the specified positive bound, inclusive, at nanosecond resolution. Delays are at most 30s and shorter than the overall timeout. |
| `execution.require_overlap`, `execution.dispatch_window` | Optional verification conditions. Require at least two workers and assertions. The dispatch window must be positive and at most the overall timeout. |
| `execution.limits.request_timeout` | Required, greater than 0s and at most 30s. |
| `execution.limits.overall_timeout` | Required, at least the request timeout and at most 5m. |
| `execution.limits.max_response_bytes` | Required, 1–1,048,576. |
| `verification.path` | Required when there are assertions. Uses the same path rules as `request.path` and is fetched with GET on the delivery origin. |
| `verification.headers` | Optional. Uses the same rules as `request.headers`. Delivery headers are scoped to delivery. |
| `state_assertions` | Optional list. Each entry has a unique JSON Pointer `path` and an `equals` scalar. An endpoint and a nonempty assertion list must appear together. |

Durations use Go syntax, such as `250ms`. The overall timeout includes delays, every delivery, and verification. Each delivery has its own request timeout. Verification uses the request timeout or the remaining overall budget, whichever ends first.

## Target policy

Accept dotted-decimal IPv4 in `127.0.0.0/8` and bracketed IPv6 loopback `::1`, including equivalent IPv6 spellings. An explicit port must be canonical decimal from 1 to 65535. Reject hostnames (including `localhost`), IPv4-mapped IPv6, zones, alternate IPv4 spellings, credentials, and non-HTTP(S) schemes. The target carries the origin only. The request path carries path and query.

Execution revalidates the scenario and applies only the delivery or verification path and query to the validated origin. Both phases share a dedicated HTTP/1.1 transport that disables proxies, uses fresh connections, and validates the literal IP and port before dialing. It performs no DNS resolution and uses normal TLS certificate verification. Redirect statuses 300, 301, 302, 303, 305, 307, and 308 and protocol upgrade status 101 are rejected. Final statuses outside 200–599 are rejected as transport errors.

Loopback constrains Faultline's connections. The service receiving a request can still call external systems or modify external state.

## Planning, delivery, and reporting

The planner assigns IDs from the original body-list positions or repetition numbers. It shuffles those IDs first when requested and then assigns delays to plan slots using a local seeded PRNG. Each batch contains consecutive plan slots up to the worker limit. Workers are ready before a shared barrier releases the batch. Per-slot delays start at that barrier. The next batch waits for its predecessor to finish and for the between-batch pause. A stable plan permits different dispatch, network arrival, and completion orders across runs.

Each delivery uses the configured method, request target, headers, and selected body. It preserves any event ID in that body. The engine caps connections per host at the worker count and uses them once. It performs no application retries. A delivery error stops new scheduling and cancels and joins in-flight workers. Already attempted deliveries retain their observations. A server may have committed an effect before a connection failed. Exactly-once delivery is outside the protocol guarantee.

A client attempt begins when its dispatch observation is recorded, immediately before the engine prepares and submits the HTTP request. Its completion is recorded after exchange and response handling return, including error handling within the exchange. Response headers count once the transport returns a final HTTP status. A completed response read also requires the body to finish within the configured byte limit. The transport caps response headers at 64 KiB and disables automatic decompression. Deliveries discard bodies. Verification temporarily holds its bounded JSON document. Both read at most one extra body byte to detect overflow.

Dispatch and completion ranks are one-based and counted independently across the run. Offsets use the same monotonic run origin, sampled before live plan generation and any initial delay. Duration is completion offset minus dispatch offset. Peak client in-flight counts the interval from a recorded dispatch until its recorded completion. Batch dispatch spread is the difference between the first and last observed client dispatch in each batch, with zero for fewer than two attempts. Reports show the maximum spread across batches. Dialing, body handling, and client scheduling are included in these observations, which cannot establish server-side overlap.

Delivery completes when every planned response is fully read within its limits, including 4xx and 5xx responses. A delivery error ends execution as failed. Overall deadline expiry during delivery ends it as incomplete. Interrupt or caller cancellation during delivery ends it as canceled. The verification phase has a separate outcome.

Dry-run performs no DNS lookups or target connections. Dry-run and live summaries redact paths, queries, headers, payloads, assertion values, and verification evidence. Live summaries emit fixed error classifications in place of raw network errors.

## Verification

After completed delivery, one same-origin GET retrieves evidence. When configured, overlap requires peak client in-flight of at least two, and the dispatch window requires each batch's spread to fit the limit. If both conditions are configured, both must hold. An unmet condition skips the GET and yields `INCONCLUSIVE`. A 2xx verification response is eligible for parsing as a single JSON document. Duplicate object keys at any depth, malformed JSON or Unicode, and nesting deeper than 128 levels are rejected.

Assertion paths use the string form of JSON Pointer. Use `""` for the root, `~1` for a literal slash, `~0` for a literal tilde, and zero-based array indexes without leading zeros. [RFC 6901](https://www.rfc-editor.org/rfc/rfc6901.html)

The `equals` value may be a string, a JSON-syntax number, a boolean, or explicit null. Quote values like `"1"` to check for a string. Numbers use exact decimal equality, so `1.0` equals `1`. A present null matches only null. A present value of a different type is a mismatch. A path that cannot resolve is missing evidence.

| Verdict | Meaning |
| --- | --- |
| `PASS` | All configured delivery status checks and any state assertions matched. |
| `FAIL` | A delivery status mismatched after completed execution, or every assertion resolved and at least one state value mismatched. |
| `INCONCLUSIVE` | A configured check could not be completed. Causes include incomplete delivery, unmet concurrency conditions, unavailable or invalid evidence, missing paths, and interrupted or timed-out verification. |
| `NOT_EVALUATED` | No delivery status checks or state assertions were configured. |

Handled cancellation takes precedence and exits 130. Delivery failure or incompleteness exits 1, even when a delivery already returned an unexpected status. After completed delivery, an explicit status mismatch takes precedence over the state verdict and exits 3, unless verification was canceled. Within state verification, missing evidence takes precedence over state value mismatches. The report retains the individual observations. HTTP status alone cannot establish a business outcome.

See the [report and replay contract](reporting.md) and [exit code table](../README.md#exit-codes).

## Local report inspector

`internal/ui` embeds its HTML, CSS, and JavaScript in the binary. It binds to literal IPv4 loopback and accepts the exact Host printed by the CLI. The server rejects foreign browser origins and sends no CORS headers. Its CSP permits same-origin assets and validation requests and blocks framing and inline scripts. Static paths are exact and have no filesystem mapping.

The browser reads an optional startup report that the CLI validated once. File selection and drag-and-drop send JSON to a same-origin validation endpoint. The endpoint uses the same 2 MiB report reader and validator as replay, limits concurrent validations, and returns validated JSON or a fixed error. The listener has header, read, write, and idle timeouts. No endpoint accepts a filename, executes a scenario, or writes a report. The page renders report strings as text and derives its views from the validated JSON.

The trace table plots observed client intervals from the report's monotonic offsets. A point marks an interval narrower than one CSS pixel, including zero-duration intervals. The table shows a scroll hint when columns overflow. Exact timings remain in interval details and raw JSON. Planned batch delays appear separately. The page holds the selected report in memory and makes no external requests.

## Demo backend

`faultline demo` binds to IPv4 loopback. `POST /order-events` accepts a synthetic JSON event with a string `event_id`. Buggy mode creates an order on every valid delivery. Fixed mode stores up to 10,000 distinct IDs and returns 200 for repeats or 201 for new orders. Once capacity is reached it returns 503 for unseen IDs. `GET /state` returns the order and accepted delivery counts. State resets on restart. Ctrl+C closes the listener and allows up to two seconds for active requests to finish.

The separate `race-buggy` mode splits the duplicate check and insert into two locked sections. `race-fixed` makes the operation atomic. Both deduplicate sequential deliveries. For a controlled concurrent pair, send `X-Faultline-Demo-Barrier: 2` on both requests for the same event ID. The rendezvous lets both buggy checks complete before either inserts. In fixed mode it pairs arrivals before the atomic operation. The gate holds one pending request for up to one second. A second request for the same event releases the pair. An arrival for a different event, or a wait that ends in timeout or cancellation, fails the gate and returns 503 when the connection still permits a response. Omit the header for sequential delivery. This server-side demo gate is separate from the client batch barrier and measured timing.
