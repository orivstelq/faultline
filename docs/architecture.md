# Day 1 architecture

`cmd/faultline` is the executable entry point. `internal/cli` handles arguments, exit codes, and redacted output. `internal/scenario` owns the versioned YAML model, parser, and validation rules. The only direct dependency is the YAML parser. The CLI reads scenarios from local files. JSON reports and assertion evaluation are future work.

## Scenario version 1

One YAML mapping is allowed per file, up to 256 KiB and 16 nesting levels below the root. Unknown fields, duplicate keys, nulls, aliases, anchors, merge keys, and explicit YAML type tags are rejected. Use unquoted decimal integers for counts and limits. Use strings for durations, header values, bodies, and assertion values. Quote strings that YAML would otherwise interpret as a different type.

| Field | Rule |
| --- | --- |
| `version` | Required integer, `1`. |
| `target` | Required HTTP(S) origin with a literal loopback address and an optional port and trailing slash. |
| `request.method` | Required. One of GET, HEAD, POST, PUT, PATCH, DELETE, or OPTIONS. |
| `request.path` | Required. Starts with a single slash and may contain a query. Use percent escapes for spaces and other non-ASCII or reserved characters where appropriate. Fragments and backslashes are rejected. |
| `request.headers` | Optional mapping of HTTP header names to strings. Names must be unique case-insensitively. Host, framing, hop-by-hop, and proxy headers are reserved. |
| `request.body` | Optional string, including an empty string. Use a block scalar or quote structured content. |
| `execution.request_count` | Required, 1–1000. |
| `execution.concurrency` | Required, 1–32 and no greater than request count. |
| `execution.initial_delay`, `execution.between_requests` | Optional, 0–30s each, default 0s. Each delay before a scheduled request must be shorter than the overall timeout. |
| `execution.limits.request_timeout` | Required, greater than 0s and at most 30s. |
| `execution.limits.overall_timeout` | Required, at least the request timeout and at most 5m. |
| `execution.limits.max_response_bytes` | Required, 1–1,048,576. |
| `state_assertions` | Optional list. Each entry has a nonblank string `key` and a string `equals`. No assertion is evaluated during validation or dry-run. |

Durations use Go syntax, such as `250ms` and `1m30s`. The validation bounds describe accepted declarations. A future executor must enforce runtime limits.

## Target policy

Accept dotted-decimal IPv4 in `127.0.0.0/8` and bracketed IPv6 loopback `::1`, including equivalent IPv6 spellings. An explicit port must be canonical decimal from 1 to 65535. Reject hostnames (including `localhost`), IPv4-mapped IPv6, zones, alternate IPv4 spellings, credentials, and non-HTTP(S) schemes. The target carries the origin only. The request path carries path and query.

The future executor must preserve the validated scheme and authority when applying the request path and query. It must use a dedicated HTTP transport with proxies disabled, including environment-configured proxies. Its dial function must validate each concrete destination as a literal loopback IP and dial that exact IP and validated port with no DNS resolution. Reject all redirects and preserve TLS certificate verification for HTTPS. These checks are mandatory even for a scenario that passed static validation.

Dry-run performs no DNS lookups or target connections. It displays validated metadata and suppresses all scenario values that can carry arbitrary secrets. Validation errors avoid echoing raw YAML or URLs. CLI usage errors exit with status 2, and scenario, output, or unavailable execution errors exit with status 1.
