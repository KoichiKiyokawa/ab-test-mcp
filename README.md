# abflow

A/Bテストの計画登録・ユーザー合意・事前A/A・2回のA/B検定（CUPED対応）をローカルで制御する stdio MCP サーバーです。

## 始め方（Codex / Claude Code など）

MCP Elicitation（フォーム入力）に対応したクライアント（Codex / Claude Code など）で、このリポジトリを開いて次のように依頼してください。

> このリポジトリをビルドして、`abflow` MCP サーバーとして登録して

登録後にクライアントを再起動してください。自分のデータを使うには「A/Bテストの計画を abflow で登録して」と依頼します。「abflow をサンプルで試したい」と依頼すると、購入率を比べる7日間の合成データの実験を、確認フォームから始められます。任意で [SKILL.md](SKILL.md) をスキルディレクトリに配置できます。

## 使い方

1. `ab_register` で、実験の目的と測る指標を確認します。事前データから期間ごとに検出できる差の目安を表示します。期間を選び、開始日時と計画を確認してください。見つけたい差や CUPED を指定する場合は、期間を選ぶ画面から詳細設定を開いてください。
2. `ab_next` — 実験開始前に過去データで A/A を1回実行します。
3. `ab_sql` — 本番の割付に使う DuckDB 用 SHA-256 SQL を出力します。
4. `ab_next` — 中間判定日（look1）・最終判定日（look2）の2回だけ累積データを分析します（全体 α=0.05、各回 0.025 を比較数で Bonferroni 配分、SRM 閾値 0.001）。

### EC実験の主指標

売上（対象ユーザー1人あたり）が初期選択です。継続率、購入率、カート追加率と、チームが追加したKPIを選べます。

新しい指標が必要なら「KPIを足す」と依頼し、測りたいものを「返品したユーザーの割合を減らしたい」のように伝えてください。エージェントが会話をもとにKPIの案を作ります。`ab_kpi_add` が示す測り方と改善の向きを確認すると保存され、次回の計画登録でも選べます。各実験の DuckDB には、確認した測り方で集計した値を `metric` 列に入れてください。条件を満たした人の割合または1人あたりの平均として比較します。

継続率では、実験開始時に割り付けた対象者の再訪または再購入を、最終判定日までの観測期間で集計します。購入経験者の再購入を測る場合は、対象者を購入経験者にそろえてください。事前データと実験データの `metric` 列には、選んだ行動が各集計終了日までにあったかを `0` または `1` で記録します。

継続率を主指標にする場合は、対象ユーザー1人あたりの売上が現行版比で何%まで下がってもよいかを売上ガードレールとして記録します。最終レポートは継続率の結果と、売上を別途確認するための条件を返します。採用前に売上を確認してください。

## ユーザーの振り分け

実験の登録時に、16 バイトの乱数を16進数で表したソルトを生成し、実験計画に保存します。

1. `ソルト + ":" + user_id` の SHA-256 を計算します。
2. ハッシュの先頭15桁（60ビット）を整数として読み、`10000` で割った余りをバケット番号にします。
3. `バケット番号 × 群数 ÷ 10000` の小数点以下を切り捨て、群番号を決めます。2群なら `0～4999` が対照群、`5000～9999` が施策群です。

同じ実験で `user_id` と群数が同じなら、毎回同じ群になります。事前 A/A ではソルトに `-aa` を付け、A/B では登録時のソルトを使います。本番の割り付けには `ab_sql` が出力する SQL を使います。

実験固有のソルトとユーザー ID を SHA-256 でハッシュし、10,000 バケットに分ける点は Statsig と共通です。上記の計算式は abflow の割り付けを再現するためのものです。[Statsig の公式資料](https://docs.statsig.com/sdks/how-evaluation-works)

## DuckDB テーブル仕様

事前データと実験データをユーザー単位に集計し、ローカルの DuckDB ファイルに用意します。両方のテーブルで、主指標に合わせて `metric` 列の値をそろえてください。

- **平均値**を比べる場合、たとえば売上なら各ユーザーの購入金額の合計を記録します。未購入者は `0` です。[`examples/init.sql`](examples/init.sql) は平均値用の最小サンプルです。新しいファイルを作るには `duckdb mean-demo.duckdb < examples/init.sql` を実行してください。
- **割合**を比べる場合、たとえば購入率なら期間中に1回以上購入した人を `1`、それ以外の人を `0` とします。下記のスクリプトで購入率を試す場合は、登録画面で事前データに `historical_cvr`、実験データに `observed_cvr` を選んでください。

DB の場所が分かっていれば、依頼にパスを添えてください。サーバーの作業ディレクトリに候補が1つなら、そのファイルを使います。`ABFLOW_DATABASE` 環境変数でファイルの絶対パスを指定することもできます。サーバーは7日・14日・21日分がそろった最新の事前データを選び、登録前に利用するテーブルと集計時刻を表示します。

[`scripts/seed.sh`](scripts/seed.sh) は売上と購入率の合成データを別々のテーブルに作成します。出力先には新しいファイル名を指定してください。

```sh
# 1. 事前データ (historical / historical_cvr) と空の実験データ (observed / observed_cvr) を生成
./scripts/seed.sh --out demo.duckdb --users 200000

# 2. ab_register 後に state JSON から look1 / look2 の観測データを投入
./scripts/seed.sh observed --state "$HOME/Library/Application Support/abflow/<id>.json" --effects "0,0.03"
```

| 列名 | historical | observed | 型・意味 |
| --- | --- | --- | --- |
| `duration_days` | 必須 | 必須 | `INTEGER`（累積観測日数。historical は 7/14/21 日分） |
| `cutoff_at` | 必須 | 必須 | `TIMESTAMPTZ`（集計終了時点） |
| `user_id` | 必須 | 必須 | `VARCHAR`（ランダム化単位） |
| `metric` | 必須 | 必須 | `DOUBLE`（ユーザー単位の指標。未発生は `0`、`binary` は `0`/`1`） |
| `pre_metric` | CUPED時必須 | CUPED時必須 | `DOUBLE`（実験開始前の共変量） |
| `actual_group` | 不要 | 必須 | `INTEGER`（実際の割付ログ `0`〜`N-1`） |

- `(duration_days, cutoff_at, user_id)` は一意にしてください。
- サーバーは実データの DuckDB を読み取り専用で開きます。サンプルは同意を受けた後に状態ディレクトリ内に専用の DuckDB を作り、事前データと中間・最終判定用の合成データを保存します。サンプルの判定も計画の日時に従います。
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
