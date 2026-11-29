# ADR-0005: The MCP protocol layer becomes nlink-jp/mcp — both eras

| Field | Value |
|-------|-------|
| Status | **Accepted** (2026-11-28) |
| Date | 2026-11-28 |
| Binds | bigquery-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | Organization ADR-030 (every MCP implementation speaks both eras and takes its protocol layer only from nlink-jp/mcp); issue nlink-jp/bigquery-mcp#1 |

## Context

`internal/mcpserver`, `internal/transport` and `internal/jsonrpc` were a hand-written stdio MCP server, ported from
data-toolbox-mcp, fixed at 2024-11-05 and speaking the legacy era only (the `initialize` handshake), so a modern-only
client of the 2026-07-28 revision could not reach it. bigquery-mcp belongs to family C (mcpserver; nlink-jp/mcp's
server-migration §1), whose reference implementation is data-toolbox-mcp (its ADR-0013). The re-measurement of the
real peers (2026-11-27, ADR-030 §7) is recorded in asn-lookup's ADR-0001: Claude Code 2.1.311, gem-agent and lagent
are all dual-era.

## Decision

> Decisions 1 (`mcpserver` keeps its shape), 2 (the transport), 3 (`Workers`, `QueueDepth`, the logger) and the signal cancellation (`signal.NotifyContext`) are superseded by ADR-0006: the server runs through `mcptool.New` and mcptool's `serve.Run` (which takes the signals too), and `internal/mcpserver` and `internal/transport` are gone. mcptool decodes the arguments; an argument error names the argument in `details.argument`, a missing required one is `missing_argument`, and `retryable` is written only when true. The options are mcptool's defaults with the repository's logger, the same values.

Follow the common policy (nlink-jp/mcp's `docs/en/server-migration.md`, v0.3.0), with these items for this
repository:

1. **The shape seen from outside stays (policy §2).** `mcpserver.New(name, version, transport, logger)`,
   `RegisterTool`, `Tool`, `ToolHandler`, `RawResult` and `ContentBlock` stay; nothing is added. `Serve(ctx)` calls
   `AddTool` in registration order, then `ToolServer.Serve`. Each handler's `(any, error)` becomes the same result as
   before (a `RawResult` verbatim, any other value one JSON text block, a `*toolerr.Error` its
   `{code, message, retryable, details}` JSON as an isError, any other error its text as an isError). The server sets
   no instructions, as before.
2. **Transport (policy §2)**: `transport.NewStdioTransport(in, out)` stays as the holder of the two streams (`In`,
   `Out`); its 8 MiB `bufio.Scanner` and read/write code go. `internal/jsonrpc`, used only by the protocol layer, goes.
3. **Options (policy §2)**: `Workers` 1 (calls were served one at a time), `QueueDepth` 256; the logger is the one
   `internal/logging` builds (without one, `New` logs Warn and above to stderr).
4. **Behaviour that changes (policy §4)**:
   - An unknown tool is -32602 instead of -32601; `ping` gets `{}` instead of -32601.
   - `tools/*` before initialize is -32602, and so are `arguments` that is not an object.
   - A request with `"id":null` gets -32600 (it was silent, as a notification).
   - The line cap goes from 8 MiB to 16 MiB, so BigQuery's 1 MB SQL limit is still reported by BigQuery
     (`invalid_query`); a line over the cap gets -32600 and reading goes on (it stopped). A blank line is no longer
     answered (it got -32700).
   - A failed write to stdout stops the server (it was logged and reading went on).
   - A panic in a tool is answered -32603 and the server goes on (it ended the process).
   - The version moves from a fixed 2024-11-05 to legacy negotiation and the modern era.
   - SIGINT and SIGTERM (`signal.NotifyContext`) cancel the server's ctx, even mid-read: the running call is
     cancelled and `Serve` returns within the module's shutdown grace (5 s); it returns nil, so the caller's
     `context.Canceled` check goes.
5. **Cancellation (policy §5)**: `notifications/cancelled` cancels the call's ctx. The BigQuery request in flight is
   abandoned and the handler ends with `timeout` ("the call was cancelled"), which the module does not send: a
   cancelled call gets no answer. A call cancelled before its run inserts no job; a job already inserted is not cancelled in BigQuery — it runs on to
   its end or to `job_timeout` and is billed as it was before, when the client could only wait for it.
6. **Dependency**: `github.com/nlink-jp/mcp` is added.
7. **Version**: minor (v0.2.0).

## Defects found (fixed in their own fix commit)

- A call cancelled while `jobs.get` read the billing statistics was treated like a failed `jobs.get`: the statistics
  were dropped with a warning and the rows already on the first page came back as a result, logged `ok` with no bytes
  billed. A cancellation there now ends the call (server-migration §5), with a test that fails without the fix.
- A call cancelled while it waited to retry, or part-way through reading a response, was reported as the failure
  the cancellation caused (`backend_error`, `upstream_error`), and a cancelled partition lookup was skipped like a
  failed one. Every request now reports a cancellation as itself (`timeout`, "the call was cancelled") and does not
  retry it, and `dry_run` and `query` stop after the partition lookups once cancelled. Tests cancel during a retry's wait
  and during a partition lookup. The retry test and the lookup test's `dry_run` case fail without the fix; its
  `query` case passes either way, since a cancelled `jobs.insert` is refused before it is sent.
- `parseArgs` refused an undeclared argument but took a declared one spelt in another case (`Query` for `query`),
  since encoding/json matches names case-insensitively (organization ADR-021 §4). It now refuses that by name too.
- `get_usage` read no arguments at all, so an argument sent to it was dropped silently. It now decodes through
  `parseArgs`, and a test walks every registered tool with an undeclared name and a case variant.

## Consequences

- Modern-only clients reach it too; legacy clients are answered as before.
- Tests run through the module's `client` (`internal/mcpserver`, `internal/tools`, `cmd`). The protocol-detail test
  (unknown tool as -32601) went; a test against the three probe clients was added. There is no e2e script; the live
  tests (`make live-test`) call the tool handlers directly and are unchanged.

## Alternatives considered

| Alternative | Why not |
|---|---|
| Drop `mcpserver` and register the tools on the module directly | Every tool's and test's registration would change; the thin layer leaves the tools unchanged |
| Cancel the BigQuery job (`jobs.cancel`) when a call is cancelled | A new behaviour beyond the migration, whose billing effect has not been measured; the job runs and is billed as it was before |

## References

- Organization ADR-030, ADR-025, ADR-021 §4
- nlink-jp/mcp v0.3.0: `docs/en/server-migration.md`
- data-toolbox-mcp ADR-0013 (family C's reference implementation)
- asn-lookup ADR-0001 (the re-measured peers)
- Issue nlink-jp/bigquery-mcp#1
