# Security

Report suspected vulnerabilities privately to a repository maintainer using an existing private communication channel. Avoid posting credentials, private reports, payloads, or exploit instructions in a public issue. Include the Faultline version, OS and architecture, a redacted description, and the affected command.

Faultline connects only to literal loopback addresses. Use an isolated local service you control. That service can change files, make external requests, or trigger real effects. A canceled delivery may already have reached the service.

The inspector is a read-only loopback HTTP server. It has no user authentication and assumes other processes with local access are trusted. A startup report is available to clients that can reach the listener and supply its Host. Browser imports are validated in memory. Reports can be forged. Treat them as observations from the supplied source, with no assurance of provenance. Replay restores the plan using separately supplied YAML.

Unix publication relies on directory ownership and permissions. Windows publication fails closed pending an ACL-safe path. See [the report contract](docs/reporting.md) and [architecture](docs/architecture.md).
