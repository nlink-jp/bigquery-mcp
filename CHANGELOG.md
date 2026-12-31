# Changelog

## [Unreleased]

## [0.3.1] - 2026-12-31

### Fixed

- Release archives no longer contain the absolute paths of the machine that built
  them (`go build -trimpath`), and `make verify-release` refuses an
  archive that does.
- Linux archives record `root:root` as the owner of every file. They named the
  account that built them.
- Built with Go 1.27.5, which `go.mod` now requires (it was 1.25.0). The
  published binaries were built with Go 1.27.4, whose standard library has
  GO-2026-7037, GO-2026-7038, GO-2026-7039, GO-2026-7049, GO-2026-7051 and
  GO-2026-7052.

## [0.3.0] - 2026-11-29

### Changed

- **The MCP tools run on the organization's tool-conventions module,
  nlink-jp/mcptool** (ADR-0006, organization ADR-031): arguments are decoded
  before a tool runs, the server is run by mcptool's `serve.Run`, and the
  error type is mcptool's. What a client sees:
  - **`retryable` is written only when true**; absent means false (it was
    always written). ADR-0004's "always present" is superseded.
  - **Argument errors name the argument** in `details.argument`.
    `dataset`, `table` or `query` left out (or `null`) is
    `missing_argument`, worded `missing required argument "…"` (it was
    `invalid_arguments`, "… is required"); an empty one stays
    `invalid_arguments` with today's message. An unknown name, a name in
    another case or a wrong type is worded `unknown argument "…"` /
    `argument "…" must be …`; `dry_run`'s `max_rows` is refused as an
    unknown argument (it was "dry_run takes no max_rows").
  - `<`, `>` and `&` arrive unescaped in result rows, schema descriptions
    and error texts. The values are the same.
  - `get_usage`'s table gains `missing_argument` and `internal_error`.
  - With several problems in one call, the first one reported may change
    (unknown → missing → type).

### Fixed

- A whitespace-only `dataset`, `table` or `query` passed the empty check and
  reached BigQuery. It is refused as empty (`invalid_arguments`).
- An error with no code came back as plain text, and a result that could
  not be encoded as a JSON-RPC error. Both are `internal_error`.
- A `null` query parameter (`"params": {"a": null}`, or `{"type": …,
  "value": null}`) was sent as an empty STRING (or an empty value of the
  named type), so a query meant to compare with NULL ran on `''` instead.
  It is refused (`invalid_arguments`, `details.argument: "params"`); NULL is
  written in the SQL.
- A whitespace-only `project` on `list_datasets`, `list_tables` or
  `describe_table` was used as the project id instead of the configured
  default. It is refused (`invalid_arguments`); leaving it out still means
  the default.
- A number in the explicit parameter form went through float64:
  `{"type": "INT64", "value": 1000000}` was sent as `1e+06`, and NUMERIC or
  BIGNUMERIC values lost digits; an inferred integer past 2^53 was sent as
  a rounded FLOAT64. A number is now read exactly: a whole number within
  the INT64 range is an INT64 (`1.0` as `1`, `1e16` as
  `10000000000000000`), an explicit INT64 that is not exactly one is
  refused (`1.5`, `1.0000000000000001`), and a number for any other
  explicit type goes as written. A
  number outside FLOAT64's range is refused by name instead of with the
  generic "must be a string, number, …" message.
- `max_bytes` held only the rows: everything else in the response was given
  a fixed 4 KiB, so a wide schema (or the note and warnings) could take the
  response past the budget ADR-0003 sets for it. The response is measured as
  written and rows come off the end, `truncated_by: "max_bytes"`, until it
  fits — a single row wider than the budget included, which used to be
  returned whatever its size; when the rest alone is over, no rows are
  returned. A result stopped by `max_bytes`, or by `max_rows` already at
  its ceiling, no longer suggests raising `max_rows`, and the query log
  counts the rows returned.

### Dependencies

- `github.com/nlink-jp/mcptool` v0.1.6 is added; `github.com/nlink-jp/mcp`
  becomes v0.4.0 (mcptool requires it).

## [0.2.0] - 2026-11-28

### Added

- **The MCP server speaks both eras of the protocol** (ADR-0005): the
  2026-07-28 revision, whose clients probe with `server/discover`, as well as
  the earlier `initialize` handshake (2025-11-25, 2025-06-18, 2024-11-05; it was
  fixed at 2024-11-05). The protocol layer is now the organization's shared
  module nlink-jp/mcp (organization ADR-030); the tools and their results are
  unchanged.

### Changed

- Protocol details now follow the module:
  - an unknown tool is -32602 (it was -32601); `ping` is answered `{}` (it was
    -32601);
  - `tools/list`, `tools/call` and unknown methods before `initialize` are
    refused with -32602;
  - `arguments` that is not an object is refused with -32602;
  - a request with `"id":null` gets -32600 (it was silent, as a notification);
  - a line may be up to 16 MiB (it was 8 MiB); a longer one gets -32600 and
    reading goes on (it stopped the server); a blank line is skipped (it got
    -32700); a batch gets -32600; a line that is not JSON is answered
    "parse error";
  - a failed write to stdout stops the server (it was logged and reading went
    on);
  - a panic in a tool is answered -32603 and the server goes on (it ended the
    process);
  - up to 256 calls wait behind a running one; more are refused with -32603
    "server busy";
  - `notifications/cancelled` now cancels the call: the BigQuery request in
    flight is abandoned and the call is not answered. A query cancelled before
    it runs starts no job; a job already running in BigQuery runs on to its end
    or to `job_timeout` and is billed, as before;
  - SIGINT and SIGTERM end the server even while it waits for input: the
    running call is cancelled and the server exits within the module's
    shutdown grace (5 s).

  Requests piped in are still all answered before the server exits at end of
  input.

- `make package` runs `govulncheck ./...` first (`make vuln`) and stops on a
  finding, so a release cannot be built past one.
- `make vuln` — and so `make package` — scans every platform in `PLATFORMS`,
  with the environment `build-all` builds each with. It scanned the host's
  build alone, so an advisory in a Linux- or Windows-only package could not
  stop a release.

### Fixed

- A `query` cancelled while the billing statistics were read came back as a
  result built from the first page, logged `ok` with no bytes billed; the
  cancellation now ends the call.
- A call cancelled while it waited to retry, or part-way through a response,
  was reported as a backend or upstream error; a cancellation is now reported
  as itself and not retried.
- A declared argument spelt in another case (`Query` for `query`) was taken;
  every tool now refuses it by name (organization ADR-021 §4).
- `get_usage` dropped any argument sent to it silently; it now refuses one, as
  every tool does.

## [0.1.2] - 2026-11-04

### Changed

- **The config file is read by nlink-jp/toml** (v0.1.1) instead of the
  third-party `BurntSushi/toml`, so the server carries no TOML code from
  outside the organization. The file reads as before: unknown keys are still
  refused, each named in the error.

### Fixed

- **`make verify-release` now fails closed.** Its last block chained unzip, the
  packaged binary's `--version` and `spctl` with `&&` and ended the whole chain
  in `|| true`, so a zip that did not unpack or a binary that did not run exited
  0 and the upload proceeded. Each step is now judged on its own, the packaged
  binary's `--version` must contain the tag being released, and only the
  informational `spctl` line may be ignored. Matches the org template
  (CONVENTIONS.md §Code Signing → Verifying a release).
- **The Linux archives no longer carry macOS file metadata.** macOS `tar` wrote
  each bundled file's extended attributes (`com.apple.provenance`, and a Dropbox
  attribute where the tree is synced) into the `.tar.gz` twice: as AppleDouble
  `._` members, which GNU tar extracts as stray `._<name>` files beside the real
  ones, and as `LIBARCHIVE.xattr.*` / `SCHILY.xattr.*` pax headers, which it
  reports as unknown keywords. `make package` now archives with
  `COPYFILE_DISABLE=1 tar --no-xattrs`; each setting stops one of the two.
  Archives already published still carry them; the files themselves are
  unaffected.

### Internal

- `make verify-release` also judges each Linux archive: no AppleDouble or other
  macOS metadata members — listed with `--options 'tar:!mac-ext'`, because a
  plain macOS listing folds `._` members away — no extended attributes as pax
  headers, and exactly the canonical binary, `README.md` and `LICENSE`, compared
  in the C locale.
- The Linux-archive check in `make verify-release` reads each archive's pax
  headers with Python's `tarfile` instead of grepping the decompressed stream,
  which also matched file text that names the keywords (a bundled CHANGELOG,
  for one).

## [0.1.1] - 2026-09-21

### Fixed

- All six MCP tool schemas now set `additionalProperties: false` at the top
  level, as organization ADR-021 §10 requires, so a client validating
  arguments against the schema refuses a mistyped parameter instead of
  forwarding it. `parseArgs` already rejected unknown fields, so both halves
  of the contract now agree.

### Added

- `TestEveryToolSchemaIsClosed` — walks the production registry via a real
  `tools/list` and fails if any tool's top-level schema omits
  `additionalProperties: false` or sets it true.
- `TestParamsObjectStaysOpen` — the nested `params` object of `dry_run` and
  `query` must keep `additionalProperties: true`: its keys are the caller's
  own named query parameters, which no schema can enumerate, so closing it
  would reject every parameterised query. Only the top level is closed, and
  the exception is now protected against a future sweep.
- `TestUnknownArgumentIsRejected` — proves the strictness is real and not
  merely declared: a misspelled `max_rows` comes back as
  `invalid_arguments` naming the field, rather than silently falling back to
  the configured default.

## [0.1.0] - 2026-09-06

### Added

- Six MCP tools over stdio: `list_datasets`, `list_tables`,
  `describe_table`, `dry_run`, `query`, `get_usage`.
- The gate inside `query`: dry run through `jobs.insert`, then
  `statement_not_allowed` unless BigQuery classified the statement as
  `SELECT`, `dataset_not_allowed` against an optional `[access] datasets`
  allowlist (tables and routines), `budget_exceeded` when the billed
  estimate (MiB rounding, 10 MiB per table) exceeds
  `[budget] max_bytes_billed`. Nothing runs when a check fails.
- Runs as client-named jobs with `maximumBytesBilled`, `jobTimeoutMs` and
  the label `bigquery-mcp: true`; billing statistics read from `jobs.get`.
- Rows as column-keyed objects (nested records, repeated fields, ISO 8601
  timestamps); explicit caps `max_rows` and `[results] max_bytes` with
  `truncated`, `truncated_by` and `total_rows` accounting; no server-side
  files.
- Named query parameters, typed by inference or as `{type, value}`.
- Error contract `{code, message, retryable, details}` from one BigQuery
  reason table; one jittered retry for retryable failures; every produced
  code documented in `get_usage`.
- Byte-based warnings: a partitioned table scanned whole, an imprecise
  estimate.
- `doctor` subcommand: ADC → billing project reach → jobs IAM.
- Sectioned TOML config with strict keys; Application Default Credentials
  (`golang.org/x/oauth2/google`), no BigQuery SDK.
- Opt-in live tests (`make live-test`) against a real project.
