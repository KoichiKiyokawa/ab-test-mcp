import { expect, test, type Page } from "@playwright/test";

test.use({ viewport: { width: 375, height: 812 } });

async function assignCart(page: Page, group: 0 | 1 | "unavailable") {
  const visitors: string[] = [];
  await page.route("**/api/assignment", async (route) => {
    const { placement, user_id } = route.request().postDataJSON();
    if (placement !== "cart-threshold") return route.fallback();
    if (group === "unavailable") await route.fulfill({ status: 503, json: { error: "unavailable" } });
    else await route.fulfill({ json: { experiment_id: "cart-threshold-demo", group } });
    visitors.push(user_id);
  });
  return visitors;
}

async function openCart(page: Page, product: string, count: number) {
  await page.goto(`/products/${product}`);
  await page.getByRole("combobox", { name: "数量" }).selectOption(String(count));
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await page.getByRole("link", { name: "カートを見る" }).click();
}

for (const group of [0, "unavailable"] as const) {
  test(`${group === 0 ? "対照群" : "配信失敗時"}は不足額のみを案内し、購入手続きに進める`, async ({ page }) => {
    const visitors = await assignCart(page, group);
    await openCart(page, "mug", 2);
    await expect.poll(() => visitors.length).toBe(1);
    await expect(page.getByText("あと ￥1,040 で送料無料")).toBeVisible();
    await expect(page.getByRole("link", { name: /詳細を見る/ })).toHaveCount(0);
    await page.getByRole("link", { name: "購入手続きへ" }).click();
    await expect(page.getByRole("heading", { name: "購入手続き" })).toBeVisible();
    await expect(page.getByText("￥4,510", { exact: true })).toBeVisible();
  });
}

test("施策群は不足額に応じて商品を案内し、商品詳細で追加したときに初めて送料無料になる", async ({ page }) => {
  const visitors = await assignCart(page, 1);
  await openCart(page, "mug", 1);
  const suggestion = page.getByRole("link", { name: /詳細を見る/ });
  await expect(suggestion).toHaveAttribute("href", "/products/basket");
  await page.getByRole("button", { name: "白釉のマグカップの数量を増やす" }).click();
  await expect(suggestion).toHaveAttribute("href", "/products/towel");
  await expect(suggestion).toContainText("コットンのフェイスタオル");
  await expect(suggestion).toContainText("￥1,320");
  await expect(suggestion).toContainText("￥5,280");
  await expect(page.getByText("￥4,510", { exact: true })).toBeVisible();
  expect(visitors).toHaveLength(1);

  await suggestion.click();
  await expect(page.getByRole("heading", { name: "コットンのフェイスタオル" })).toBeVisible();
  await expect(page.getByRole("link", { name: "カート 2点" })).toBeVisible();
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await page.getByRole("link", { name: "カートを見る" }).click();
  const summary = page.getByRole("complementary", { name: "注文の概要" });
  await expect(summary.getByText("無料", { exact: true })).toBeVisible();
  await expect(summary.getByText("￥5,280", { exact: true })).toHaveCount(2);
  await expect(suggestion).toHaveCount(0);
  expect(visitors).toHaveLength(1);
});

test("空のカートと送料無料のカートは割り付けず、数量を減らして対象になった時に割り付ける", async ({ page }) => {
  const visitors = await assignCart(page, 1);
  await page.goto("/cart");
  await expect(page.getByText("カートに商品が入っていません")).toBeVisible();
  await openCart(page, "mug", 3);
  await expect(page.getByText("無料", { exact: true })).toBeVisible();
  expect(visitors).toHaveLength(0);

  const suggestion = page.getByRole("link", { name: /詳細を見る/ });
  await page.getByRole("button", { name: "白釉のマグカップの数量を減らす" }).click();
  await expect(suggestion).toHaveAttribute("href", "/products/towel");
  expect(visitors).toHaveLength(1);
  await page.getByRole("button", { name: "白釉のマグカップの数量を増やす" }).click();
  await expect(suggestion).toHaveCount(0);
  expect(visitors).toHaveLength(1);
});

test("施策群でも1点では不足額を満たせない場合は商品を案内しない", async ({ page }) => {
  const visitors = await assignCart(page, 1);
  await openCart(page, "towel", 1);
  await expect.poll(() => visitors.length).toBe(1);
  await expect(page.getByText("あと ￥3,680 で送料無料")).toBeVisible();
  await expect(page.getByRole("link", { name: /詳細を見る/ })).toHaveCount(0);
});

test("注文で在庫がなくなった商品とカート内の商品を候補から外す", async ({ page }) => {
  await assignCart(page, 1);
  await openCart(page, "towel", 20);
  await page.getByRole("link", { name: "購入手続きへ" }).click();
  await page.getByRole("main").getByRole("link", { name: "ログイン", exact: true }).click();
  await page.getByRole("button", { name: "デモ会員でログイン" }).click();
  await page.getByRole("button", { name: "注文を確定する" }).click();
  await expect(page.getByRole("heading", { name: "ご注文を受け付けました" })).toBeVisible();

  await openCart(page, "notebook", 3);
  await expect(page.getByText("あと ￥380 で送料無料")).toBeVisible();
  await expect(page.getByRole("link", { name: /詳細を見る/ })).toHaveAttribute("href", "/products/mug");
});
