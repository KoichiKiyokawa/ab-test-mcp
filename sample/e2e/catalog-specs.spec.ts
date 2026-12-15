import { devices, expect, test, type Page } from "@playwright/test";

test.use({ ...devices["Pixel 7"] });

async function mockAssignment(page: Page, group: 0 | 1 | "unavailable") {
  const placements: string[] = [];
  await page.route("**/api/assignment", async (route) => {
    const { placement } = route.request().postDataJSON();
    placements.push(placement);
    if (group === "unavailable") {
      await route.fulfill({ status: 503, json: { error: "assignment unavailable" } });
    } else {
      await route.fulfill({ json: { experiment_id: `${placement}-demo`, group } });
    }
  });
  return placements;
}

for (const group of [0, "unavailable"] as const) {
  test(`${group === 0 ? "A群" : "割り付け失敗時"}は従来の一覧から商品詳細を開ける`, async ({ page }) => {
    const placements = await mockAssignment(page, group);
    const response = page.waitForResponse("**/api/assignment");
    await page.goto("/products");
    await (await response).finished();
    const mug = page.getByRole("link", { name: "白釉のマグカップ" });
    await expect(mug).toContainText("￥1,980");
    await expect(page.locator(".product-card dl")).toHaveCount(0);
    expect(placements).toEqual(["catalog-specs"]);
    await mug.click();
    await expect(page.getByRole("heading", { level: 1, name: "白釉のマグカップ" })).toBeVisible();
  });
}

test("B群は一覧で素材とサイズを比べ、仕様をタップして詳細を開ける", async ({ page }) => {
  const placements = await mockAssignment(page, 1);
  await page.goto("/products?category=kitchen");
  const mug = page.getByRole("link", { name: "白釉のマグカップ" });
  const tray = page.getByRole("link", { name: "オークの木製トレー" });
  await expect(mug.locator("dt")).toHaveText(["素材", "サイズ"]);
  await expect(mug.locator("dd")).toHaveText(["陶器", "直径 8.5 cm × 高さ 8 cm・約 280 ml"]);
  await expect(tray.locator("dd")).toHaveText(["天然木（オーク）", "幅 28 cm × 奥行 18 cm"]);
  await expect(page.getByRole("link", { name: "琥珀色のリブグラス" })).toContainText("在庫なし");
  await mug.getByText("陶器").click();
  await expect(page).toHaveURL(/\/products\/mug$/);
  await expect(page.getByRole("heading", { level: 1, name: "白釉のマグカップ" })).toBeVisible();
  expect(placements).toEqual(["catalog-specs"]);
});

test("検索結果が0件の間は割り付けず、価格条件を緩めて商品が表示されたら割り付ける", async ({ page }) => {
  const placements = await mockAssignment(page, 1);
  await page.goto("/search?q=コップ&max=1500");
  await expect(page.getByText("商品が見つかりませんでした")).toBeVisible();
  expect(placements).toEqual([]);
  await page.getByRole("combobox", { name: "価格", exact: true }).selectOption("2000");
  await expect(page.locator(".product-card dl")).toHaveCount(2);
  await page.getByRole("checkbox", { name: "在庫ありのみ" }).check();
  await expect(page.locator(".product-card dl")).toHaveCount(1);
  expect(placements).toEqual(["catalog-specs"]);
});

test("トップのおすすめ商品とそこから開いた詳細では一覧の実験に割り付けない", async ({ page }) => {
  const placements = await mockAssignment(page, 1);
  await page.goto("/");
  await expect(page.getByRole("link", { name: "暮らしの道具を探す" })).toBeVisible();
  await expect(page.locator(".product-card dl")).toHaveCount(0);
  await page.getByRole("link", { name: "白釉のマグカップ" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "白釉のマグカップ" })).toBeVisible();
  expect(placements).toEqual(["home-cta"]);
});
