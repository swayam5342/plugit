# PlugIt architecture

PlugIt (`github.com/swayam5342/plugit`) is the `plugit` command: a terminal app
built on [plugit-core](https://github.com/swayam5342/plugit-core), the library
that parses API descriptions, curates tools and serves them over MCP.

The app imports only `github.com/swayam5342/plugit-core` (package `core`) and
`github.com/swayam5342/plugit-core/model`. `internal/archtest` enforces this
(`TestAppImportsOnlyCore`) and guards the app's protocol branches
(`TestNoUnregisteredProtocolBranch`).

| Package | What it is |
|---|---|
| `cmd/plugit` | `main`: runs the isolate parse child first, then the CLI |
| `internal/cli` | The cobra commands: add, run, serve, install, sync, lint and the rest |
| `internal/tui` | The terminal UI: the tool picker, detail view, sync and try-it |
| `internal/config` | `plugit.yaml` and each API's manifest, with atomic writes |
| `internal/store` | The call log (SQLite) |
| `internal/clients` | MCP client configs (Claude Desktop, Claude Code, Cursor, ...) |
| `internal/secrets` | Secret references (`keyring:`, `env:`), resolved only in the app |
| `internal/oauthstore` | OAuth refresh tokens in the OS keyring |

The library's own design, contracts and threat-model boundaries are in
plugit-core's [ARCHITECTURE.md](https://github.com/swayam5342/plugit-core/blob/main/ARCHITECTURE.md).
