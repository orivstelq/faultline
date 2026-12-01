# Faultline architecture

`cmd/faultline` handles interrupt cancellation. `internal/cli` handles arguments, exit codes, and redacted output. `internal/scenario` loads and validates YAML, `internal/execute` sends bounded HTTP requests, and `internal/demo` serves an isolated in-memory order backend. YAML is the only direct dependency.

Scenario loading uses a nonblocking open on Unix, checks that the opened file is the regular file inspected before opening, and bounds the read independently of the file size. This rejects directories, FIFOs, devices, and sockets as scenario inputs. Symlinks to regular files are supported. Scenario loading fails closed on non-Unix platforms.

## Scenario version 1

One YAML mapping is allowed per file, up to 256 KiB and 16 nesting levels below the root. Unknown fields, duplicate keys, nulls, aliases, anchors, merge keys, and explicit YAML type tags are rejected. Use unquoted decimal integers for counts and limits. Use strings for durations, header values, bodies, and assertion values. Quote strings that YAML would otherwise interpret as a different type.

| Field | Rule |
| --- | --- |
| `version` | Required integer, `1`. |
| `target` | Required HTTP(S) origin with a literal loopback address and an optional port and trailing slash. |
| `request.method` | Required. One of GET, HEAD, POST, PUT, PATCH, DELETE, or OPTIONS. |
| `request.path` | Required. Starts with a single slash and may contain a query. Use percent escapes for spaces and other non-ASCII or reserved characters where appropriate. Fragments and backslashes are rejected. A live run requires a path and query that Go can send verbatim. |
| `request.headers` | Optional mapping of HTTP header names to strings. Names must be unique case-insensitively. Host, framing, hop-by-hop, and proxy headers are reserved. |
| `request.body` | Optional string, including an empty string. Use a block scalar or quote structured content. |
| `execution.request_count` | Required, 1–1000. |
| `execution.concurrency` | Required, 1–32 and no greater than request count. Live execution requires 1. |
| `execution.initial_delay`, `execution.between_requests` | Optional, 0–30s each, default 0s. Each delay before a scheduled request must be shorter than the overall timeout. |
| `execution.limits.request_timeout` | Required, greater than 0s and at most 30s. |
| `execution.limits.overall_timeout` | Required, at least the request timeout and at most 5m. |
| `execution.limits.max_response_bytes` | Required, 1–1,048,576. |
| `state_assertions` | Optional list. Each entry has a nonblank string `key` and a string `equals`. Dry-run accepts declarations. Live execution requires an empty list. |

Durations use Go syntax, such as `250ms` and `1m30s`. The overall timeout includes the initial delay and all deliveries and intervening delays. Each request timeout covers connection and response reading.

## Target policy

Accept dotted-decimal IPv4 in `127.0.0.0/8` and bracketed IPv6 loopback `::1`, including equivalent IPv6 spellings. An explicit port must be canonical decimal from 1 to 65535. Reject hostnames (including `localhost`), IPv4-mapped IPv6, zones, alternate IPv4 spellings, credentials, and non-HTTP(S) schemes. The target carries the origin only. The request path carries path and query.

Execution revalidates the scenario and applies only the request path and query to the validated origin. A dedicated HTTP/1.1 transport disables proxies, uses fresh connections, and validates the exact literal IP and port before dialing, with no DNS resolution. Normal TLS certificate verification applies. The transport never follows redirects. Redirect statuses 300, 301, 302, 303, 305, 307, and 308 and protocol upgrade status 101 end the run as failed.

Loopback constrains Faultline's connections. The service receiving a request can still call external systems or modify external state.

## Delivery and reporting

Each planned delivery repeats the configured method, request target, headers, and body, including any event ID. The HTTP serializer handles standard framing, header casing, and optional surrounding header whitespace. The engine waits for each response before applying the between-request delay. It performs no application retries and uses single-use HTTP/1.1 connections to avoid Go's automatic reuse retries. If a server commits an effect and the connection closes before a response, the effect is unknown. Faultline cannot guarantee exactly-once delivery.

An attempt begins when the engine submits a delivery to the transport. A confirmed response means the transport returned an HTTP status, even if reading the body later fails. The executor accepts at most 64 KiB of response headers, disables automatic decompression, and streams the response body into a discard sink. It reads at most one byte beyond the configured body limit to detect overflow. A delivery records its sequence, elapsed time from run start and duration measured with a monotonic clock, HTTP status when available, and a fixed error classification. Scenario readings, response limits, and the request-count cap bound report and executor memory.

Completion means all planned deliveries returned bounded responses, regardless of HTTP status except rejected redirects and protocol upgrades. The first delivery error ends the run as failed. Overall deadline expiry ends it as incomplete. Interrupt or caller cancellation ends it as canceled. No HTTP outcome establishes business correctness. JSON reports and state assertion evaluation remain future work.

Dry-run performs no DNS lookups or target connections. It suppresses the path, query, headers, payload, and assertion values. Live summaries contain timing, counts, status codes, and fixed error classifications. Neither validation errors nor live summaries echo raw network errors or scenario secrets.

## Demo backend

`faultline demo` binds to IPv4 loopback. `POST /order-events` accepts a synthetic JSON event with a string `event_id`. Buggy mode creates an order on every valid delivery. Fixed mode stores up to 10,000 distinct IDs and returns 200 for repeats or 201 for new orders. Once capacity is reached it returns 503 for unseen IDs. `GET /state` returns the order and accepted delivery counts. State resets on restart. Ctrl+C closes the listener and allows up to two seconds for active requests to finish.
