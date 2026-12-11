# abflow

A/Bテストの計画登録・ユーザー合意・事前A/A・2回のA/B検定（CUPED対応）をローカルで制御する stdio MCP サーバーです。

## 始め方（Codex / Claude Code など）

MCP Elicitation（フォーム入力）に対応したクライアント（Codex / Claude Code など）で、このリポジトリを開いて次のように依頼してください。

> このリポジトリをビルドして、`abflow` MCP サーバーとして登録して

登録後にクライアントを再起動し、「A/Bテストの計画を abflow で登録して」と依頼すれば使い始められます。任意で [SKILL.md](SKILL.md) をスキルディレクトリに配置できます。

## 使い方

1. `ab_register` — フォームで実験条件・DB・CUPED有無を入力し、過去7/14/21日のMDE候補から期間を選んで計画を確定します。
2. `ab_next` — 実験開始前に過去データで A/A を1回実行します。
3. `ab_sql` — 本番の割付に使う DuckDB 用 SHA-256 SQL を出力します。
4. `ab_next` — 中間判定日（look1）・最終判定日（look2）の2回だけ累積データを分析します（全体 α=0.05、各回 0.025 を比較数で Bonferroni 配分、SRM 閾値 0.001）。

## DuckDB テーブル仕様

ユーザー単位に集計した2テーブルをローカルの DuckDB ファイルに用意します（サンプル: `duckdb demo.duckdb < examples/init.sql`）。

| 列名 | historical | observed | 型・意味 |
| --- | --- | --- | --- |
| `duration_days` | 必須 | 必須 | `INTEGER`（累積観測日数。historical は 7/14/21 日分） |
| `cutoff_at` | 必須 | 必須 | `TIMESTAMPTZ`（集計終了時点） |
| `user_id` | 必須 | 必須 | `VARCHAR`（ランダム化単位） |
| `metric` | 必須 | 必須 | `DOUBLE`（ユーザー単位の指標。未発生は `0`、`binary` は `0`/`1`） |
| `pre_metric` | CUPED時必須 | CUPED時必須 | `DOUBLE`（実験開始前の共変量） |
| `actual_group` | 不要 | 必須 | `INTEGER`（実際の割付ログ `0`〜`N-1`） |

- `(duration_days, cutoff_at, user_id)` は一意にしてください。
- サーバーは DuckDB を read-only で開き、固定の `SELECT` のみ実行します。
- 状態ファイルは OS の設定ディレクトリ配下 `abflow/<id>.json` に保存されます（`-state DIR` で変更可）。

<details>
<summary>手動セットアップ</summary>

前提: Go 1.27 以上と DuckDB CLI（`PATH` に `duckdb` があること）。

```sh
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o abflow ./cmd/abflow
```

```sh
# Codex
codex mcp add abflow -- /absolute/path/to/abflow serve

# Claude Code
claude mcp add abflow -- /absolute/path/to/abflow serve
```

```toml
# ~/.codex/config.toml などに直接書く場合
[mcp_servers.abflow]
command = "/absolute/path/to/abflow"
args = ["serve"]
tool_timeout_sec = 1800
```

</details>
