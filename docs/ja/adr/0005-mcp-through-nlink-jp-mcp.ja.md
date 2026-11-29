# ADR-0005: MCP のプロトコル層を nlink-jp/mcp にする — 新旧両方の時代を話す

| 項目 | 値 |
|-------|-----|
| Status | **Accepted**（2026-11-28） |
| Date | 2026-11-28 |
| Binds | bigquery-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | 組織 ADR-030（MCP の実装は新旧両方の時代を話し、プロトコル層は nlink-jp/mcp だけから取る）。issue nlink-jp/bigquery-mcp#1 |

## Context

`internal/mcpserver`・`internal/transport`・`internal/jsonrpc` は、data-toolbox-mcp から移植した手書きの stdio MCP
サーバだった。版は固定の 2024-11-05 で、旧方式（`initialize` の握手）だけを話す。そのため、2026-07-28 版の新方式
専用のクライアントからはつながらない。bigquery-mcp は家系 C（mcpserver。nlink-jp/mcp の文書 server-migration §1）
に属し、その参照実装は data-toolbox-mcp（同リポの ADR-0013）である。実際の相手の測り直し（2026-11-27、ADR-030 §7）
は asn-lookup の ADR-0001 にある。Claude Code 2.1.311・gem-agent・lagent は、どれも両対応だった。

## Decision

> 決定 1（`mcpserver` の形を残す）・2（transport）・3（`Workers`・`QueueDepth`・ログ）と、信号の取り消し（`signal.NotifyContext`）は、ADR-0006 で置き換えた。サーバは `mcptool.New` と mcptool の `serve.Run` で動き（信号も `serve.Run` が受け持つ）、`internal/mcpserver`・`internal/transport` は消えた。引数は mcptool が読み、引数の誤りは `details.argument` に名前を挙げ、必須の欠けは `missing_argument` になる。`retryable` は true のときだけ書く。選択肢は mcptool の既定とリポのロガーで、値は同じである。

共通の方針（nlink-jp/mcp の `docs/ja/server-migration.ja.md`、v0.3.0）に従う。このリポに当てはまる項目は次のとおり。

1. **外から見える形は変えない（方針 §2）。** `mcpserver.New(name, version, transport, logger)`・`RegisterTool`・
   `Tool`・`ToolHandler`・`RawResult`・`ContentBlock` を残し、足すものは無い。`Serve(ctx)` は、登録順に `AddTool`
   してから `ToolServer.Serve` を呼ぶ。各ハンドラの `(any, error)` は、これまでと同じ形の結果に写す（`RawResult` は
   そのまま、それ以外の値は JSON の text block 1 つ、`*toolerr.Error` はその `{code, message, retryable, details}`
   の JSON の isError、ほかの error は文の isError）。instructions は、これまでどおり出さない。
2. **transport（方針 §2）**: `transport.NewStdioTransport(in, out)` は、入出力の入れ物として残す（`In`・`Out`）。
   8 MiB の `bufio.Scanner` と、読み書きの処理は消す。`internal/jsonrpc` は、プロトコル層だけが使っていたので消す。
3. **選択肢（方針 §2）**: `Workers` は 1（呼び出しは 1 つずつ処理していた）、`QueueDepth` は 256。ログは、リポの
   `internal/logging` が作る slog をそのまま渡す。ロガーがなければ、`New` は Warn 以上を stderr に出す。
4. **変わる振る舞い（方針 §4）**:
   - 未知のツールは -32601 から -32602 になる。`ping` には -32601 ではなく `{}` を返す。
   - initialize の前の `tools/*` は -32602 になる。オブジェクトでない `arguments` も -32602 になる。
   - `"id":null` の要求は -32600 になる（これまでは通知として黙っていた）。
   - 1 行の上限は 8 MiB から 16 MiB になる。BigQuery の SQL の上限 1 MB は、これまでどおり BigQuery が
     （`invalid_query` で）知らせる。上限を超えた行は -32600 を返して読み続ける（これまでは止まった）。空行には
     答えなくなる（これまでは -32700）。
   - stdout への書き込みの失敗で止まる（これまではログに出して読み続けた）。
   - ツールの panic には -32603 を返し、サーバは動き続ける（これまではプロセスが終わった）。
   - 版は 2024-11-05 固定から、旧方式の交渉と新方式に変わる。
   - SIGINT・SIGTERM（`signal.NotifyContext`）で、読み取りの途中でもサーバの ctx が取り消される。動いている呼び出しは
     取り消され、`Serve` はモジュールのシャットダウンの猶予（5 秒）のうちに戻る。`Serve` は nil を返すので、呼び出し側の
     `context.Canceled` の見分けを消す。
5. **取り消し（方針 §5）**: `notifications/cancelled` で呼び出しの ctx が取り消される。送っている途中の BigQuery への
   要求は捨て、ハンドラは `timeout`（「the call was cancelled」）で終わる。モジュールはこれを送らない（取り消された
   呼び出しには答えない）。実行の前に取り消された呼び出しは、ジョブを入れない。すでに入れたジョブは BigQuery 側では
   取り消さない。終わるか `job_timeout` に達するまで動き、これまで（クライアントが待つしかなかったとき）と同じだけ
   課金される。
6. **依存**: `github.com/nlink-jp/mcp` を足す。
7. **版**: minor を上げる（v0.2.0）。

## 見つけた不具合（別の fix コミットで直した）

- `jobs.get` で課金の統計を読んでいる途中に取り消されると、`jobs.get` の失敗と同じに扱っていた。統計を警告つきで
  落とし、最初のページにあった行を結果として返し、課金のバイト数なしで `ok` と記録した。そこでの取り消しは、呼び出しを
  終わらせるようにした（server-migration §5）。直す前に落ちる試験つき。
- 再試行を待っている途中や、応答を読んでいる途中で取り消された呼び出しを、取り消しが引き起こした失敗（`backend_error`・
  `upstream_error`）として報告していた。取り消されたパーティションの照会も、失敗した照会と同じく読み飛ばしていた。いまは、
  どの要求も取り消しを取り消し（`timeout`、「the call was cancelled」）として報告して再試行せず、`dry_run` と `query` は、
  取り消されたらパーティションの照会の後で止まる。試験は、再試行の待ちの途中と、パーティションの照会の途中で取り消す。
  直す前に落ちるのは、再試行の試験と、照会の試験の `dry_run` の場合である。照会の試験の `query` の場合は、どちらでも
  通る。取り消された `jobs.insert` は、送る前に断られるからである。
- `parseArgs` は、宣言していない引数を拒んでいたが、大文字小文字の違う宣言済みの名前（`query` に対する `Query`）は
  受け入れていた。encoding/json が名前を大文字小文字を区別せずに突き合わせるためである（組織 ADR-021 §4）。これも
  名前を挙げて拒むようにした。
- `get_usage` は引数をまったく読んでおらず、送られた引数を黙って捨てていた。`parseArgs` で読むようにし、登録された
  全ツールに、宣言していない名前と大文字小文字の違う名前を送る試験を足した。

## Consequences

- 新方式専用のクライアントからもつながる。旧方式のクライアントには、これまでどおり答える。
- 試験はモジュールの `client` で動かす（`internal/mcpserver`・`internal/tools`・`cmd`）。プロトコルの細かな振る舞いの
  試験（未知のツールを -32601 とするもの）は外し、探りのクライアント 3 種の組み合わせを足した。e2e のスクリプトは
  無い。live 試験（`make live-test`）はツールのハンドラを直接呼んでおり、変わらない。

## Alternatives considered

| 案 | 採らない理由 |
|---|---|
| `mcpserver` を消し、ツールを直接モジュールに登録する | ツールと試験の登録の形がすべて変わる。薄い層を残せば、ツールは変わらない |
| 呼び出しが取り消されたら BigQuery のジョブも取り消す（`jobs.cancel`） | 移行を越えた新しい振る舞いであり、課金への効き目は測っていない。ジョブはこれまでどおりに動き、課金される |

## References

- 組織 ADR-030、ADR-025、ADR-021 §4
- nlink-jp/mcp v0.3.0: `docs/ja/server-migration.ja.md`
- data-toolbox-mcp ADR-0013（家系 C の参照実装）
- asn-lookup ADR-0001（実際の相手の測り直し）
- issue nlink-jp/bigquery-mcp#1
