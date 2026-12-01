`faultline help <command>` or `faultline <command> --help` shows command-specific usage for `run`, `plan`, `replay`, `demo`, and `ui`. The top-level help and version commands also accept `--help` and `--version`.

| Flag | Behavior |
| --- | --- |
| `--dry-run` | Validate and plan a run without connecting. Text prints a redacted preview. JSON produces the same report as `plan`. |
| `--format text\|json` | Choose stdout format. `plan` defaults to JSON. `run` and `replay` default to text. |
| `--report FILE` | For `run`, `plan`, and `replay`, write a [new report file](../../docs/reporting.md) on Unix. For `ui`, load a report at startup. |
| `--from REPORT` | Required for `replay`. Check the saved plan against the supplied scenario before delivery. |
| `--mode MODE` | Choose the bundled demo backend. The default is `fixed`. |
| `--port PORT` | Listen on IPv4 loopback. `demo` defaults to 8080 and `ui` defaults to 0. Port 0 lets the OS choose. |
| `--open` | Ask the system to open the inspector URL in a browser. |

Summaries go to stdout. Usage, setup, and validation diagnostics go to stderr.
