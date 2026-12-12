import { devices, expect, test, type Page } from "@playwright/test";

test.use({ ...devices["Pixel 7"] });

const hint = "全角・半角どちらも使えます。ハイフンは省略できます。";

async function mockPostalAssignment(page: Page, result: 0 | 1 | 404 | 503) {
  const visitors: string[] = [];
  await page.route("**/api/assignment", async (route) => {
    const body = route.request().postDataJSON();
    if (body.placement !== "postal-format") return route.fallback();
    visitors.push(body.user_id);
    if (result === 404 || result === 503) {
      return route.fulfill({ status: result, json: { error: result === 404 ? "no active experiment" : "assignment unavailable" } });
    }
    return route.fulfill({ json: { experiment_id: "postal-format-demo", group: result } });
  });
  return visitors;
}

async function openCheckout(page: Page) {
  await page.goto("/products/mug");
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await page.getByRole("link", { name: "カートを見る" }).click();
  await page.getByRole("link", { name: "購入手続きへ" }).click();
}

async function fillGuestAddress(page: Page) {
  await page.getByRole("textbox", { name: "メールアドレス" }).fill("guest@example.com");
  await page.getByRole("textbox", { name: "お名前" }).fill("佐藤 テスト");
  await page.getByRole("textbox", { name: "住所" }).fill("東京都千代田区 0-0-0（デモ）");
  return page.getByRole("textbox", { name: "郵便番号" });
}

async function confirmOrder(page: Page) {
  await page.getByRole("button", { name: "注文を確定する" }).click();
  await expect(page.getByRole("heading", { name: "ご注文を受け付けました" })).toBeVisible();
  await expect(page.getByText("白釉のマグカップ × 1", { exact: true })).toBeVisible();
}

for (const [label, result] of [["A", 0], ["未割り付け", 404], ["割り付け失敗", 503]] as const) {
  test(`${label}では全角の郵便番号を拒否し、半角に直すと注文できる`, async ({ page }) => {
    const visitors = await mockPostalAssignment(page, result);
    await openCheckout(page);
    const postal = await fillGuestAddress(page);
    await expect.poll(() => visitors.length).toBe(1);
    await expect(page.getByText(hint)).toHaveCount(0);
    await expect(postal).toHaveAttribute("placeholder", "100-0000");
    await postal.fill("１００－００００");
    await page.getByRole("button", { name: "注文を確定する" }).click();
    await expect(postal).toBeFocused();
    expect(await postal.evaluate((input: HTMLInputElement) => input.validity.patternMismatch)).toBe(true);
    await postal.fill("100-0000");
    await confirmOrder(page);
  });
}

test("Bでは郵便番号の桁数とハイフンの位置を検証し、全角のまま注文できる", async ({ page }) => {
  await mockPostalAssignment(page, 1);
  await openCheckout(page);
  const postal = await fillGuestAddress(page);
  await expect(postal).toHaveAccessibleDescription(hint);
  await expect(page.getByText(hint)).toBeVisible();
  for (const value of ["100-0000", "１００0000", "100－００００", "１００-0000"]) {
    await postal.fill(value);
    expect(await postal.evaluate((input: HTMLInputElement) => input.validity.valid)).toBe(true);
  }
  for (const value of ["１０－０００００", "１００－０００", "１００－０００Ａ"]) {
    await postal.fill(value);
    await page.getByRole("button", { name: "注文を確定する" }).click();
    await expect(postal).toBeFocused();
    expect(await postal.evaluate((input: HTMLInputElement) => input.validity.patternMismatch)).toBe(true);
  }
  await postal.fill("１００－００００");
  await confirmOrder(page);
});

test("空のカートと登録済みの配送先は対象外で、手入力に切り替えたときだけ割り付ける", async ({ page }) => {
  const visitors = await mockPostalAssignment(page, 1);
  await page.goto("/checkout");
  await expect(page.getByRole("heading", { name: "カートに商品が入っていません" })).toBeVisible();
  await page.goto("/login");
  await page.getByRole("button", { name: "デモ会員でログイン" }).click();
  await expect(page.getByRole("heading", { name: "注文履歴", level: 1, exact: true })).toBeVisible();
  await openCheckout(page);
  const saved = page.getByRole("checkbox", { name: "登録済みの配送先を使う" });
  const postal = page.getByRole("textbox", { name: "郵便番号" });
  await expect(saved).toBeChecked();
  await expect(postal).toHaveCount(0);
  expect(visitors).toHaveLength(0);
  await saved.uncheck();
  await expect(postal).toHaveAccessibleDescription(hint);
  expect(visitors).toEqual([expect.any(String)]);
  await saved.check();
  await expect(postal).toHaveCount(0);
  await confirmOrder(page);
  expect(visitors).toHaveLength(1);
});
