import { expect, test } from "@playwright/test";

test.use({ viewport: { width: 1280, height: 900 } });

test("ゲストが商品を検索し、送料を確認して注文する", async ({ page }) => {
  const mug = "白釉のマグカップ";

  await page.goto("/");
  await page.getByRole("textbox", { name: "商品を検索" }).fill("コップ");
  await page.getByRole("button", { name: "検索", exact: true }).click();
  await expect(page.getByRole("heading", { name: "検索結果" })).toBeVisible();
  await expect(page.getByText("2件の商品")).toBeVisible();

  await page.getByRole("combobox", { name: "価格", exact: true }).selectOption("1500");
  await expect(page.getByText("商品が見つかりませんでした")).toBeVisible();
  await page.getByRole("combobox", { name: "価格", exact: true }).selectOption("2000");
  await expect(page.getByRole("link", { name: "琥珀色のリブグラス" })).toBeVisible();
  await page.getByRole("checkbox", { name: "在庫ありのみ" }).check();
  await expect(page.getByText("1件の商品")).toBeVisible();
  await expect(page.getByRole("link", { name: "琥珀色のリブグラス" })).toHaveCount(0);

  await page.getByRole("link", { name: mug }).click();
  await expect(page.getByRole("heading", { name: mug })).toBeVisible();
  await page.getByRole("combobox", { name: "数量" }).selectOption("2");
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await expect(page.getByRole("status")).toContainText("2点をカートに入れました。");
  await page.getByRole("link", { name: "カートを見る" }).click();

  const summary = page.getByRole("complementary", { name: "注文の概要" });
  await expect(summary.getByText("￥550", { exact: true })).toBeVisible();
  await expect(summary.getByText("￥4,510", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: `${mug}の数量を増やす` }).click();
  await expect(summary.getByText("無料", { exact: true })).toBeVisible();
  await expect(summary.getByText("￥5,940", { exact: true })).toHaveCount(2);
  await summary.getByRole("link", { name: "購入手続きへ" }).click();

  await page.getByRole("textbox", { name: "メールアドレス" }).fill("guest@example.com");
  await page.getByRole("textbox", { name: "お名前" }).fill("佐藤 テスト");
  await page.getByRole("textbox", { name: "郵便番号" }).fill("100-0000");
  await page.getByRole("textbox", { name: "住所" }).fill("東京都千代田区 0-0-0（デモ）");
  await page.getByRole("combobox", { name: "支払い方法を選択" }).selectOption("代金引換（デモ）");
  await page.getByRole("button", { name: "注文を確定する" }).click();
  await expect(page.getByRole("heading", { name: "ご注文を受け付けました" })).toBeVisible();
  await expect(page.getByText(`${mug} × 3`, { exact: true })).toBeVisible();
  await expect(page.getByText("代金引換（デモ）", { exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "カート 0点" })).toBeVisible();

  const orderNumber = await page.getByText(/^HD-[A-F0-9]{8}$/).innerText();
  await page.reload();
  await expect(page.getByText(orderNumber, { exact: true })).toBeVisible();
});
