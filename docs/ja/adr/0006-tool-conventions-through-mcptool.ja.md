# ADR-0006: ツールの作法を nlink-jp/mcptool にする

| 項目 | 値 |
|-------|-----|
| Status | **Accepted**（2026-11-29） |
| Date | 2026-11-29 |
| Binds | bigquery-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | 組織 ADR-031（MCP のツールの作法を 1 つのモジュールに置き、サーバは写すのをやめる）。issue nlink-jp/bigquery-mcp#2 |

## Context

ADR-0005 で、プロトコル層を nlink-jp/mcp に移した。その上の作法は、data-toolbox-mcp から写したままだった。
- `internal/mcpserver`（`New`・`RegisterTool`・`Tool`・`RawResult`、結果と誤りの写し）
- `internal/transport`（入出力の入れ物）
- `parseArgs`・`argNames`（厳格な引数の読み取り）
- `internal/toolerr` の `Error` 型（`Retryable` を常に書く）・`New`・`Newf`・`WithDetails`・`AsRetryable`・`Is`
- 起動の差し替え口（`notifyContext`）

bigquery-mcp は家系 C で、ジョブの管理も work_dir も持たない。誤りの `retryable` は、mcptool の設計で「true のときだけ書く」と決めた欄の、元になった実装である（mcptool の RFP の利用者の判断 2）。

## Decision

mcptool の移行の方針（`docs/ja/migration.ja.md`、v0.1.6 まで）に従う。このリポに当てはまる項目は次のとおり。

1. **ツールの登録（方針 §2.1）**: 記述は `mcptool.Tool` にし、`tools.Register(ms, …)` が登録順に `mcptool.Add`（5 本）・`AddNoArgs`（`get_usage`）で登録する。ハンドラは読み取り済みの引数の構造体を受け取る。`dry_run` は `query` と同じ構造体（`max_rows` を持つ）を使い、スキーマに無い `max_rows` を受け取ってから自分で断っていた。`dry_run` だけの構造体（`query`・`params`）に分け、`max_rows` は mcptool が未知の名前として断る。`params` の入れ子のオブジェクトは、これまでどおり開いている。`internal/mcpserver`・`internal/transport`・`parseArgs`・`argNames` は消す。
2. **エラーの型（方針 §1）**: `internal/toolerr` は、コードの定数と文書化した一覧（`Codes`）だけのパッケージになる。誤りは `mcptool.NewError`・`Errorf`・`With`・`WithDetails`・`AsRetryable` で作る。`Codes` に、mcptool が返す `missing_argument`・`internal_error` の行を足す（`get_usage` の表に出る）。
3. **ハンドラとエラー（方針 §2.2）**:

| 失敗 | いま | これから | details |
|---|---|---|---|
| `dataset`・`table`・`query` が無い・`null` | `invalid_arguments`（「… is required」） | `missing_argument`（mcptool の `missing required argument "…"`） | `argument: <名前>` |
| それらが空・空白だけ | `invalid_arguments`（空のときだけ。空白だけは BigQuery に届いていた） | `invalid_arguments`（文はいまのまま） | `argument: <名前>`（いまは無い） |
| `max_rows` が 1 未満・上限を超える、`params` の値の誤り | `invalid_arguments` | `invalid_arguments`（文はいまのまま） | `argument: <名前>` を足す（上限は `hard_max_rows` も） |
| `dry_run` の `max_rows` | `invalid_arguments`（「dry_run takes no max_rows」） | `invalid_arguments`（mcptool の `unknown argument "max_rows"`） | `argument: "max_rows"` |
| 未知の名前・大文字小文字の違う名前・型の誤り | `invalid_arguments`（`invalid arguments: json: …`） | `invalid_arguments`（mcptool の `unknown argument "…"`・`argument "…" must be …`） | `argument: <名前>`（いまは無い） |
| BigQuery と門の失敗（`invalid_query`・`statement_not_allowed`・`dataset_not_allowed`・`budget_exceeded`・`access_denied`・`not_found`・`rate_limited`・`backend_error`・`timeout`・`cancelled`・`auth_error`・`duplicate`・`upstream_error`） | いまのまま | いまのまま | いまのまま |
| 結果を書き出せない・コードの無い誤り | JSON-RPC の誤り・平文の isError | `internal_error`（mcptool） | — |

   - **`retryable` は true のときだけ書く**（ADR-0004 の決定 1 の「常に書く」を置き換える）。無ければ false である。これまで `"retryable": false` を読んで分岐していたクライアントは、欄が無いことを false と読む必要がある。
   - `get_usage` は、これまでどおり平文で返す（`mcptool.Text`）。
4. **起動（方針 §2.3）**: `serve` は `mcptool.New` でサーバを作り、`tools.Register` で登録して、`serve.Run` で動かす（入出力は、試験が差し替える `serveStdin`・`serveStdout`）。BigQuery の相手を作るときの ctx は、信号では取り消さない `context.Background()` になる（作るのは起動の一度だけで、信号はその後の `serve.Run` が受け持つ）。ログは、これまでどおりリポの `internal/logging` が作る slog を `mcptool.Options{Logger}` に渡す。mcptool の既定の選択肢（`Workers` 1、`QueueDepth` 256）は、いままでの値と同じである（ADR-0005 の決定 3）。instructions は、これまでどおり出さない。
5. **門の順と応答の上限**: `query` の dry run → SELECT の検査 → 許可リスト → 予算 → 実行の順（ADR-0002）と、`max_rows`・`max_bytes` の上限（ADR-0003）は、リポに残し、変えない（方針 §1 の範囲外）。
6. **試験（方針 §5）**:
   - ツールの試験は、偽の BigQuery の上に組んだサーバを `tooltest` で開いて行う（live の試験も同じサーバを通す）。
   - `tooltest.ProbeMatrix` と `tooltest.SchemaContract` を、本物のツールの表に当てる。
   - BigQuery に届く前の断り 18 通りは、答えを全体（コード・文・details）で比べ、偽の BigQuery に何も届かないことも確かめる。引数の名前を書き換えた変異は全て落ちる。
   - `retryable` が true のときだけ書かれること、`serve` が `Workers`・`QueueDepth` を設定しないこと、リポのロガーに mcptool の警告が届くことも押さえる。
   - 移行の前後は `mcpsnap` v0.1.6 で突き合わせる（前の記録は v0.2.0。仮の請求先と使い捨ての偽の authorized_user の資格情報で、送る呼び出しはどれも引数の読み取りで断られ、BigQuery への要求は起きない）。live の試験は走らせない（本物の請求先が要る。方針 §5）。
7. **依存**: `github.com/nlink-jp/mcptool` v0.1.6 を足す（下限は v0.1.1。ADR-031 §3）。`github.com/nlink-jp/mcp` は v0.4.0 になる（mcptool が求める）。
8. **版**: minor を上げる（v0.3.0）。

## 外から見える変化（mcptool の詳細設計 §5.1 から）

- `retryable` は true のときだけ書かれる（上の 3）。
- `<`・`>`・`&` が逃がされずに届く。`\u003c`・`\u003e`・`\u0026` ではなく、そのまま届く。値は同じ。具体的には、結果の行の値（表の中身）・スキーマの説明・誤りの文（BigQuery の誤りの本文、呼び出し側の SQL や名前を引用する文、mcptool の `unknown argument "…"`）である。値の JSON は、いままでも 1 行だった。
- 引数の誤りに `details.argument` が入る。必須の欠けは `missing_argument` になる。空白だけの `dataset`・`table`・`query` も空として断る。
- 結果を書き出せないときは JSON-RPC の誤りではなく `internal_error` の結果に、コードの無い誤りは平文ではなく `internal_error` の JSON になる。
- 誤りが重なった呼び出しで、最初に返す誤りが変わりうる（未知 → 必須 → 型の順）。
- `get_usage` の表に `missing_argument`・`internal_error` の行が入る。

これらの変化は 1 つのコミットにまとめる。どれも殻を mcptool に替えたことから生じ、ほかと切り離しては得られない。

## 見つけた不具合（移行で閉じる）

- `dry_run` が、スキーマに無い `max_rows` を受け取ってから断っていた（宣言せずに受け付ける引数）。構造体を分け、mcptool が名前で断る。
- 空白だけの `dataset`・`table`・`query` が空の検査を通り、BigQuery に届いていた。空として断る。
- コードを持たない誤りが平文で、書き出せない結果が JSON-RPC の誤りで返っていた。`internal_error` にした。

この移行の独立検証で見つかったもの（v0.2.0 からあった。同じ版で直す）:

- `null` の問い合わせパラメータ（`{"a": null}`、または明示の形で `"value": null`）が Go のゼロ値になり、空の STRING（または指定の型の空の値）として送られていた。NULL と比べるつもりの問い合わせが `''` で走っていた。名前（`params`）を挙げて断る。NULL は SQL に書く。
- メタデータの 3 本で、空白だけの `project` が、設定の既定に戻らずにプロジェクト ID として使われていた。断る。省けば、これまでどおり既定になる。
- 結果の行は、リポの整形が `json.Marshal` で書いていた。これは `<`・`>`・`&` を逃がすので、「外から見える変化」が約束した「逃がさない行」が行の値では成り立たず、バイトの予算も逃がした後のバイトを数えていた。整形は HTML を逃がさずに書くようにした。
- 明示の形のパラメータの数値が float64 と `FormatFloat` を通っていた。`{"type": "INT64", "value": 1000000}` は `1e+06` で送られ、NUMERIC・BIGNUMERIC は桁を落としていた。推定の形でも、2^53 を超える整数は丸めた FLOAT64 で送られていた。数値は、桁を一度なめて正確に読む（INT64 は 19 桁までなので、それより長いものは展開しない）。INT64 の範囲の整数は INT64 にする（`1.0` は `1`、`1e16` は全桁）。明示の INT64 でちょうど整数でないものは断る。ほかの明示の型の数値は書いたとおりに送る。
- `max_bytes` が行だけを押さえていた。行以外には 4 KiB を固定で見積もっていたので、列の多いスキーマ・注記・警告で、応答は ADR-0003 が応答全体に定めた予算を超えられた。応答を書き出す形で測り、収まるまで後ろから行を外す（`truncated_by: "max_bytes"`）。予算より大きい行が 1 つだけのときも外す（これまでは大きさにかかわらず返していた）。行以外だけで超えるときは、行を返さない。ADR-0003 §2 をそのように改めた。

## Consequences

- `internal/tools` には、ツールとその検査、門、応答の上限だけが残る。`internal/toolerr` はコードとその一覧だけになる。
- 作法の不具合は mcptool の 1 回の修正で直り、下限を上げれば届く。

## Alternatives considered

| 案 | 採らない理由 |
|---|---|
| `internal/mcpserver` を残し、中で mcptool を呼ぶ | 写しが残る。ADR-031 §6 の検査（`ToolServer` を mcptool の外で作らない）も通らない |
| `retryable: false` を書き続ける | mcptool の誤りの形は全サーバで 1 つで、「true のときだけ」は mcptool の RFP で決めた（利用者の判断 2）。無いことを false と読めば足りる |

## References

- 組織 ADR-031、ADR-030、ADR-021 §4
- nlink-jp/mcptool v0.1.6: `docs/ja/migration.ja.md`、`docs/ja/design.ja.md` §5.1、`docs/ja/mcptool-rfp.ja.md` §3
- ADR-0002、ADR-0003、ADR-0004、ADR-0005、data-toolbox-mcp の ADR-0014
- issue nlink-jp/bigquery-mcp#2
