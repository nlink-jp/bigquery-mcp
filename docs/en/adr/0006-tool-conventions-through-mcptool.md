# ADR-0006: The tool conventions come from nlink-jp/mcptool

| Item | Value |
|-------|-----|
| Status | **Accepted** (2026-11-29) |
| Date | 2026-11-29 |
| Binds | bigquery-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | Organization ADR-031 (the MCP tool conventions live in one module, and servers stop copying them). Issue nlink-jp/bigquery-mcp#2 |

> The Japanese text (`docs/ja/adr/0006-tool-conventions-through-mcptool.ja.md`) is the source; this is its translation.

## Context

ADR-0005 moved the protocol layer onto nlink-jp/mcp. The conventions above it stayed as copied from data-toolbox-mcp:
- `internal/mcpserver` (`New`, `RegisterTool`, `Tool`, `RawResult`, the mapping of results and errors)
- `internal/transport` (the holder of the streams)
- `parseArgs`, `argNames` (strict argument decoding)
- `internal/toolerr`'s `Error` type (always writing `Retryable`), `New`, `Newf`, `WithDetails`, `AsRetryable`, `Is`
- the start-up hook (`notifyContext`)

bigquery-mcp is family C, with no job manager or work_dir. Its error's `retryable` is the implementation behind the field mcptool's design settled as "written only when true" (mcptool's RFP, the owner's decision 2).

## Decision

Follow mcptool's migration policy (`docs/en/migration.md`, up to v0.1.6). The items that apply here:

1. **Registering the tools (policy §2.1)**: the descriptors become `mcptool.Tool`, and `tools.Register(ms, …)` registers them in order with `mcptool.Add` (five tools) and `AddNoArgs` (`get_usage`). A handler receives its decoded argument struct. `dry_run` used `query`'s struct (with `max_rows`), accepted a `max_rows` its schema does not declare and refused it itself; it gets its own struct (`query`, `params`), and mcptool refuses `max_rows` as an unknown name. The nested `params` object stays open, as before. `internal/mcpserver`, `internal/transport`, `parseArgs` and `argNames` go.
2. **The error type (policy §1)**: `internal/toolerr` becomes the code constants and the documented list (`Codes`) only. Errors are built with `mcptool.NewError`, `Errorf`, `With`, `WithDetails` and `AsRetryable`. `Codes` gains rows for mcptool's `missing_argument` and `internal_error` (they appear in `get_usage`'s table).
3. **Handlers and errors (policy §2.2)**:

| Failure | Today | From now | details |
|---|---|---|---|
| `dataset`, `table` or `query` left out or `null` | `invalid_arguments` ("… is required") | `missing_argument` (mcptool's `missing required argument "…"`) | `argument: <name>` |
| Those empty or whitespace-only | `invalid_arguments` (empty only; whitespace reached BigQuery) | `invalid_arguments` (today's message) | `argument: <name>` (none today) |
| `max_rows` below 1 or above the ceiling, a bad `params` value | `invalid_arguments` | `invalid_arguments` (today's message) | `argument: <name>` added (with `hard_max_rows` for the ceiling) |
| `dry_run`'s `max_rows` | `invalid_arguments` ("dry_run takes no max_rows") | `invalid_arguments` (mcptool's `unknown argument "max_rows"`) | `argument: "max_rows"` |
| An unknown name, a name in another case, a wrong type | `invalid_arguments` (`invalid arguments: json: …`) | `invalid_arguments` (mcptool's `unknown argument "…"` / `argument "…" must be …`) | `argument: <name>` (none today) |
| BigQuery's and the gate's failures (`invalid_query`, `statement_not_allowed`, `dataset_not_allowed`, `budget_exceeded`, `access_denied`, `not_found`, `rate_limited`, `backend_error`, `timeout`, `cancelled`, `auth_error`, `duplicate`, `upstream_error`) | unchanged | unchanged | unchanged |
| A result that cannot be encoded, an error with no code | a JSON-RPC error, a plain-text isError | `internal_error` (mcptool) | — |

   - **`retryable` is written only when true** (superseding ADR-0004 decision 1's "always present"); absent means false. A client that branched on `"retryable": false` has to read its absence as false.
   - `get_usage` returns plain text, as before (`mcptool.Text`).
4. **Serving (policy §2.3)**: `serve` builds the server with `mcptool.New`, registers with `tools.Register` and runs it with `serve.Run` (the streams are `serveStdin` and `serveStdout`, which tests replace). The ctx the BigQuery client is created with is `context.Background()`, which no signal cancels (it is created once at start-up; the signals are `serve.Run`'s afterwards). The log is, as before, the slog the repository's `internal/logging` builds, passed in `mcptool.Options{Logger}`. mcptool's default options (`Workers` 1, `QueueDepth` 256) are the values used until now (ADR-0005 decision 3). No instructions are sent, as before.
5. **The gate order and the response caps**: `query`'s dry run → SELECT check → allowlist → budget → run (ADR-0002) and the `max_rows` / `max_bytes` caps (ADR-0003) stay in the repository, unchanged (out of scope, policy §1).
6. **Tests (policy §5)**:
   - The tool tests open, through `tooltest`, a server built over a fake BigQuery (the live tests go through the same server).
   - `tooltest.ProbeMatrix` and `tooltest.SchemaContract` run against the real tool table.
   - The 18 refusals made before BigQuery is asked are compared whole (code, message, details), with nothing reaching the fake. Every mutant that renames an argument fails.
   - So is that `retryable` is written only when true, that `serve` sets no `Workers` or `QueueDepth`, and that mcptool's warnings reach the repository's logger.
   - Before and after are compared with `mcpsnap` v0.1.6 (before: v0.2.0, with a placeholder billing project and a throwaway fake authorized_user credential; every call it sends is refused while its arguments are read, so nothing reaches BigQuery). The live tests are not run (they need a real billing project; policy §5).
7. **Dependency**: add `github.com/nlink-jp/mcptool` v0.1.6 (the floor is v0.1.1; ADR-031 §3). `github.com/nlink-jp/mcp` becomes v0.4.0 (mcptool requires it).
8. **Version**: a minor bump (v0.3.0).

## What changes outside (from mcptool's detailed design §5.1)

- `retryable` is written only when true (3 above).
- `<`, `>` and `&` arrive unescaped: as they are, not as `\u003c`, `\u003e`, `\u0026`. The values are the same. Specifically: result row values (the table's contents), schema descriptions, and error texts (BigQuery's error bodies, the messages that quote the caller's SQL or names, mcptool's `unknown argument "…"`). Values were on one line already.
- Argument errors carry `details.argument`; a missing required argument is `missing_argument`; a whitespace-only `dataset`, `table` or `query` is refused as empty.
- A result that cannot be encoded is an `internal_error` result instead of a JSON-RPC error; an error with no code is `internal_error` JSON instead of plain text.
- With several problems in one call, the first one reported may change (unknown → missing → type).
- `get_usage`'s table gains `missing_argument` and `internal_error` rows.

These changes are one commit: all of them follow from replacing the shell with mcptool and none can be had apart from the others.

## Defects found (closed by the migration)

- `dry_run` accepted a `max_rows` its schema does not declare and then refused it (an argument accepted without being declared). Its struct is split, and mcptool refuses it by name.
- A whitespace-only `dataset`, `table` or `query` passed the empty check and reached BigQuery. It is refused as empty.
- An error with no code came back as plain text, and a result that could not be encoded as a JSON-RPC error. Both are `internal_error`.

Found by the independent verification of this migration (pre-existing in v0.2.0, fixed in the same release):

- A `null` query parameter — `{"a": null}`, or the explicit form with `"value": null` — decoded into Go's zero value and was sent as an empty STRING (or an empty value of the named type): a query meant to compare with NULL ran on `''`. It is refused by name (`params`); NULL is written in the SQL.
- A whitespace-only `project` on the three metadata tools was used as the project id instead of falling back to the configured default. It is refused; leaving it out still means the default.
- Result rows were encoded by the repository's shaper with `json.Marshal`, which escapes `<`, `>` and `&`, so the unescaped rows "What changes outside" promises did not hold for row values, and the byte budget counted the escaped bytes. The shaper now encodes without HTML escaping.
- A number in the explicit parameter form went through float64 and `FormatFloat`: `{"type": "INT64", "value": 1000000}` was sent as `1e+06`, and NUMERIC or BIGNUMERIC values lost digits; an inferred integer past 2^53 went as a rounded FLOAT64. A number is read exactly, in one pass over its digits (an INT64 has at most 19, so nothing longer is expanded): a whole number within the INT64 range is an INT64 (`1.0` as `1`, `1e16` in full), an explicit INT64 that is not exactly one is refused, and a number for any other explicit type goes as written.
- `max_bytes` held only the rows: a fixed 4 KiB was kept for everything else, so a wide schema, the note or the warnings could take the response past the budget ADR-0003 sets for the whole response. The response is measured as it will be written and rows come off the end (`truncated_by: "max_bytes"`) until it fits, a single row wider than the budget included (it used to be returned whatever its size); when the rest alone is over, no rows are returned. ADR-0003 §2 is amended to say so.

## Consequences

- `internal/tools` keeps only the tools, their checks, the gate and the response caps; `internal/toolerr` only the codes and their list.
- A defect in the conventions is fixed once in mcptool and arrives when the floor is raised.

## Alternatives considered

| Option | Why not |
|---|---|
| Keep `internal/mcpserver` and call mcptool inside it | The copy stays, and ADR-031 §6's check (no `ToolServer` built outside mcptool) fails |
| Keep writing `retryable: false` | mcptool's error has one shape for every server, and "only when true" was settled in mcptool's RFP (the owner's decision 2); reading absence as false is enough |

## References

- Organization ADR-031, ADR-030, ADR-021 §4
- nlink-jp/mcptool v0.1.6: `docs/en/migration.md`, `docs/en/design.md` §5.1, `docs/en/mcptool-rfp.md` §3
- ADR-0002, ADR-0003, ADR-0004, ADR-0005, data-toolbox-mcp's ADR-0014
- Issue nlink-jp/bigquery-mcp#2
