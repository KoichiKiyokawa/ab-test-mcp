import { devices, expect, test } from "@playwright/test";

test.use({ ...devices["Pixel 7"] });

test("デモ会員がスマートフォンで購入し、ログインし直して注文履歴を確認する", async ({ page }) => {
  const mug = "白釉のマグカップ";

  await page.goto("/");
  await page.getByRole("link", { name: mug }).click();
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await page.getByRole("link", { name: "カートを見る" }).click();
  await page.getByRole("link", { name: "購入手続きへ" }).click();
  await page.getByRole("main").getByRole("link", { name: "ログイン", exact: true }).click();
  await page.getByRole("button", { name: "デモ会員でログイン" }).click();

  await expect(page.getByRole("heading", { name: "購入手続き" })).toBeVisible();
  await expect(page.getByRole("textbox", { name: "メールアドレス" })).toHaveValue("hanako@example.com");
  await expect(page.getByRole("checkbox", { name: "登録済みの配送先を使う" })).toBeChecked();
  await expect(page.getByText("東京都千代田区丸の内 0-0-0（デモ）")).toBeVisible();
  await page.getByRole("button", { name: "注文を確定する" }).click();

  await expect(page.getByRole("heading", { name: "ご注文を受け付けました" })).toBeVisible();
  const orderNumber = await page.getByText(/^HD-[A-F0-9]{8}$/).innerText();
  await page.getByRole("link", { name: "注文履歴を見る" }).click();
  await expect(page.getByRole("heading", { name: orderNumber })).toBeVisible();

  await page.getByRole("button", { name: "ログアウト" }).click();
  await expect(page.getByRole("heading", { name: "ログイン" })).toBeVisible();
  await page.getByRole("button", { name: "デモ会員でログイン" }).click();
  await expect(page.getByRole("heading", { name: "注文履歴" })).toBeVisible();
  await expect(page.getByRole("heading", { name: orderNumber })).toBeVisible();
  await expect(page.getByText(`${mug} × 1`, { exact: true })).toBeVisible();
});
