# Faultline architecture

`cmd/faultline` handles interrupt cancellation. `internal/cli` handles arguments, exit codes, and redacted output. `internal/scenario` loads and validates YAML, `internal/execute` sends bounded HTTP requests, and `internal/demo` serves an isolated in-memory order backend. YAML is the only direct dependency.

Scenario loading uses a nonblocking open on Unix, checks that the opened file is the regular file inspected before opening, and bounds the read independently of the file size. This rejects directories, FIFOs, devices, and sockets as scenario inputs. Symlinks to regular files are supported. Scenario loading fails closed on non-Unix platforms. Safe Windows file loading is a release blocker.

## Scenario version 1

One YAML mapping is allowed per file, up to 256 KiB and 16 nesting levels below the root. Unknown fields, duplicate keys, aliases, anchors, merge keys, and explicit YAML type tags are rejected. Explicit null is supported only in assertion values. Use unquoted decimal integers for counts and limits. Use strings for durations, header values, and bodies.

| Field | Rule |
| --- | --- |
| `version` | Required integer, `1`. |
| `target` | Required HTTP(S) origin with a literal loopback address and an optional port and trailing slash. |
| `request.method` | Required. One of GET, HEAD, POST, PUT, PATCH, DELETE, or OPTIONS. |
| `request.path` | Required. Starts with a single slash and may contain a query. It must be possible to send the path and query verbatim. Use percent escapes where appropriate. Fragments and backslashes are rejected. |
| `request.headers` | Optional mapping of HTTP header names to strings. Names must be unique case-insensitively. Host, framing, hop-by-hop, and proxy headers are reserved. |
| `request.body` | Optional string, including an empty string. Use a block scalar or quote structured content. |
| `execution.request_count` | Required, 1–1000. |
| `execution.concurrency` | Required, `1` for sequential delivery. |
| `execution.initial_delay`, `execution.between_requests` | Optional, 0–30s each, default 0s. Each delay before a scheduled request must be shorter than the overall timeout. |
| `execution.limits.request_timeout` | Required, greater than 0s and at most 30s. |
| `execution.limits.overall_timeout` | Required, at least the request timeout and at most 5m. |
| `execution.limits.max_response_bytes` | Required, 1–1,048,576. |
| `verification.path` | Required when there are assertions. Uses the same path rules as `request.path` and is fetched with GET on the delivery origin. |
| `verification.headers` | Optional. Uses the same rules as `request.headers`. Delivery headers are scoped to delivery. |
| `state_assertions` | Optional list. Each entry has a unique JSON Pointer `path` and an `equals` scalar. An endpoint and a nonempty assertion list must appear together. |

Durations use Go syntax, such as `250ms`. The overall timeout includes delays, every delivery, and verification. Each delivery has its own request timeout. Verification uses the request timeout or the remaining overall budget, whichever ends first.

## Target policy

Accept dotted-decimal IPv4 in `127.0.0.0/8` and bracketed IPv6 loopback `::1`, including equivalent IPv6 spellings. An explicit port must be canonical decimal from 1 to 65535. Reject hostnames (including `localhost`), IPv4-mapped IPv6, zones, alternate IPv4 spellings, credentials, and non-HTTP(S) schemes. The target carries the origin only. The request path carries path and query.

Execution revalidates the scenario and applies only the delivery or verification path and query to the validated origin. Both phases share a dedicated HTTP/1.1 transport that disables proxies, uses fresh connections, and validates the literal IP and port before dialing. It performs no DNS resolution and uses normal TLS certificate verification. Redirect statuses 300, 301, 302, 303, 305, 307, and 308 and protocol upgrade status 101 are rejected.

Loopback constrains Faultline's connections. The service receiving a request can still call external systems or modify external state.

## Delivery and reporting

Each planned delivery repeats the configured method, request target, headers, and body, including any event ID. The HTTP serializer handles standard framing, header casing, and optional surrounding header whitespace. The engine waits for each response before applying the between-request delay. It performs no application retries and uses single-use HTTP/1.1 connections to avoid Go's automatic reuse retries. If a server commits an effect and the connection closes before a response, the effect is unknown. Faultline cannot guarantee exactly-once delivery.

An attempt begins when the engine submits a delivery to the transport. Headers count once the transport returns a final HTTP status. A completed response read also requires the body to finish within the configured byte limit. The transport caps response headers at 64 KiB and disables automatic decompression. Deliveries discard bodies. Verification temporarily holds its bounded JSON document. Both read at most one extra body byte to detect overflow. Summaries use monotonic timings and fixed error classifications.

Delivery completes when every planned response is fully read within its limits, including 4xx and 5xx responses. The first delivery error ends execution as failed. Overall deadline expiry during delivery ends it as incomplete. Interrupt or caller cancellation during delivery ends it as canceled. The verification phase has a separate outcome.

Dry-run performs no DNS lookups or target connections. Dry-run and live summaries redact paths, queries, headers, payloads, assertion values, and verification evidence. Live summaries emit fixed error classifications in place of raw network errors.

## Verification

After completed delivery, one same-origin GET retrieves evidence. A 2xx response is eligible for parsing as a single JSON document. Duplicate object keys at any depth, malformed JSON or Unicode, and nesting deeper than 128 levels are rejected.

Assertion paths use the string form of JSON Pointer. Use `""` for the root, `~1` for a literal slash, `~0` for a literal tilde, and zero-based array indexes without leading zeros. [RFC 6901](https://www.rfc-editor.org/rfc/rfc6901.html)

The `equals` value may be a string, a JSON-syntax number, a boolean, or explicit null. Quote values like `"1"` to check for a string. Numbers use exact decimal equality, so `1.0` equals `1`. A present null matches only null. A present value of a different type is a mismatch. A path that cannot resolve is missing evidence.

| Verdict | Meaning |
| --- | --- |
| `PASS` | Every assertion resolved and matched. |
| `FAIL` | Every assertion resolved and at least one value mismatched. |
| `INCONCLUSIVE` | Delivery was incomplete, evidence was unavailable or invalid, a path was missing, or verification was interrupted or timed out. Missing evidence takes precedence over mismatches. |
| `NOT_EVALUATED` | The scenario declared no assertions. |

The verdict is scoped to the declared assertions. HTTP status alone cannot establish a business outcome. See the [exit code table](../README.md#exit-codes).

## Demo backend

`faultline demo` binds to IPv4 loopback. `POST /order-events` accepts a synthetic JSON event with a string `event_id`. Buggy mode creates an order on every valid delivery. Fixed mode stores up to 10,000 distinct IDs and returns 200 for repeats or 201 for new orders. Once capacity is reached it returns 503 for unseen IDs. `GET /state` returns the order and accepted delivery counts. State resets on restart. Ctrl+C closes the listener and allows up to two seconds for active requests to finish.
