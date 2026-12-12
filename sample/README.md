# 架空のECサイト

日本国内向けに、キッチン用品・収納用品・文具を販売するECサイトです。利用者はスマートフォンやPCのブラウザから、会員でもゲストでも注文できます。1チームが、商品を探す画面から注文完了までを担当します。

## 起動

Node.js 24.22 以降の 24 系または Node.js 26.12 以降と、pnpm 12.24.0 を用意し、リポジトリのルートから実行してください。

```sh
cd sample
pnpm install --frozen-lockfile
pnpm db:migrate
pnpm db:demo
pnpm dev
```

開発サーバーが表示したURLを開きます。会員として試す場合は、ログイン画面の「デモ会員でログイン」を使えます。注文はデモで、カート、会員情報、注文履歴はブラウザに保存されます。配送先には架空の情報を入力してください。

Void は `src/` の Solid SPA と `routes/` の API を同じ Cloudflare Worker として配信します。ローカルでは `pnpm dev`、本番ビルドの確認には `pnpm build` と `pnpm preview` を使います。どちらも画面と API を同じポートで配信します。

`pnpm db:migrate` はローカル D1 にテーブルを作ります。`pnpm db:demo` はトップページの実験設定がない場合にだけ、ランダムなソルトを持つデモ実験を作ります。

### 注文履歴からの再購入を試す

ローカルのデモ用に、マイグレーション後に `pnpm exec void db execute --file db/experiments/order-again.sql` を実行してください。`order-again` の設定がある場合は変更しません。

会員として注文を確定し、「注文履歴を見る」を開くと割り付けを行います。現行版では従来の注文履歴を表示します。変更版では、本人が過去に注文し、今もカートに追加できる商品を「もう一度購入する」にまとめます。現在の価格を確認して商品詳細に進めます。過去の注文金額は変わりません。

## A/B 振り分け API

トップページの商品ボタンは、`routes/api/assignment.ts` の `POST /api/assignment` が返す `group` に応じて文言を切り替えます。ログイン前後で同じ群を使うため、ブラウザに保存した訪問者 ID を `user_id` として送ります。API は TypeScript で実装し、リクエストを Valibot で検証します。

```sh
curl -s http://localhost:5173/api/assignment \
  -H 'Content-Type: application/json' \
  -d '{"user_id":"visitor-123","placement":"home-cta"}'
```

`placement` には画面の配置先を指定します。省略時は `home-cta` を使います。別の配置先で試す場合は、D1 の `ab_test_experiments.placement` に登録した値を `src/assignment.ts` の `getGroup(placement)` に渡してください。

レスポンスには `experiment_id` と、対照群 `0` または施策群 `1` を表す `group` が入ります。`user_id` または指定した `placement` が空、空白のみ、または文字列以外の場合は HTTP 400 が返ります。指定した配置先に配信中の実験がなければ、割り付けを記録せずに HTTP 404 を返します。取得に失敗した場合、画面は対照群と同じ表示になります。

### 実験設定と割り付けログ

API は `void/db` で EC の運用 DB（D1）を参照します。

- `ab_test_experiments` に実験 ID、ソルト、群数、配置先、配信状態、開始・終了時刻を保存します。トップページの商品ボタンの配置先は `home-cta` です。時刻は Unix エポックからのミリ秒で設定します。abflow で検定する実験は、計画と同じ ID・ソルト・群数で登録し、事前 A/A の通過後に配信を有効にしてください。
- `ab_test_assignments` に、API が決めた群を実験 ID と訪問者 ID の組み合わせごとに1件保存します。再リクエストでも初回の群を返します。このログが記録するのは API の割り付けです。

分析時は、D1 から割り付けログを取り出し、同じ訪問者 ID の売上や購入などと結合して、`user_id`、`actual_group`、指標を分析用 DuckDB に取り込みます。

```sh
pnpm exec void db execute --json \
  "SELECT user_id, actual_group, assigned_at FROM ab_test_assignments WHERE experiment_id = 'home-cta-demo'"
```

## E2Eテスト

`sample/` で次のコマンドを実行すると、本番ビルドを Chromium で開き、PC幅でのゲスト購入とスマートフォン幅での会員購入を確認します。

```sh
pnpm exec playwright install chromium
pnpm test:e2e
```

各テストの録画は `test-results/` 以下に `video.webm` として保存されます。

## 主な購入の流れ

```mermaid
flowchart LR
    Home[トップ] --> List[商品一覧・検索]
    List --> Product[商品詳細]
    Product --> Cart[カート]
    Cart --> Checkout[購入手続き]
    Checkout --> Complete[注文完了]
```

## ページ構成

| ページ | URL | 利用者ができること |
| --- | --- | --- |
| トップ | `/` | カテゴリやおすすめ商品から探し始める |
| 商品一覧・検索 | `/products`、`/search` | カテゴリやキーワードで商品を探し、価格や在庫で絞り込む |
| 商品詳細 | `/products/{id}` | 写真、価格、在庫、配送予定を確認し、数量を指定してカートに入れる |
| カート | `/cart` | 数量を変更し、商品代金を確認して購入手続きに進む |
| 購入手続き | `/checkout` | 配送先と支払い方法を入力し、送料込みの合計を確認して注文する |
| 注文完了 | `/checkout/complete` | 注文番号、注文内容、配送予定を確認する |
| ログイン・会員登録 | `/login`、`/signup` | ログインするか、アカウントを作る |
| 注文履歴 | `/account/orders` | 会員が過去の注文と配送状況を確認する |

利用者は検索や広告から商品詳細に直接入ることもあります。購入手続きでは、会員は登録済みの配送先を選べます。ゲストはメールアドレスと配送先を入力します。

## 実験の指標

原則として、売上を主指標にして変更の効果を判断します。再訪や再購入を促す実験では、継続率を主指標にし、売上をガードレールにする場合があります。その場合は、継続率が改善したかに加え、売上の減少が許容範囲内かを確認します。

主指標は実験ごとに選びます。チームは、このサイトで観測できる行動や注文データをもとに、必要なKPIを追加できます。

継続とみなす行動、観測期間、許容する売上の減少幅は、実験の目的に合わせて決めます。

## 写真

トップの[写真](public/assets/storefront.jpg)と[商品写真](public/assets/catalog.jpg)は ImageGen で作成した架空の商品画像です。トップは窓辺のマグカップと木製トレー、商品写真は生活雑貨6点の正方形のカタログ写真を指定しました。
