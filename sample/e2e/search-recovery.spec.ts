import { expect, test, type Page } from "@playwright/test";

const zeroResults = "/search?q=コップ&max=1500&category=kitchen&stock=1&sort=price-asc";

async function assign(page: Page, group: 0 | 1 | "unavailable") {
  await page.route("**/api/assignment", (route) => {
    if (route.request().postDataJSON().placement !== "search-recovery") return route.fallback();
    if (group === "unavailable") return route.fulfill({ status: 503, json: { error: "unavailable" } });
    return route.fulfill({ json: { experiment_id: "search-recovery-demo", group } });
  });
}

for (const group of [0, "unavailable"] as const) {
  test(`${group === 0 ? "A群" : "配信失敗時"}は従来の商品一覧リンクを表示する`, async ({ page }) => {
    await assign(page, group);
    const response = page.waitForResponse((res) =>
      res.url().endsWith("/api/assignment") && res.request().postDataJSON().placement === "search-recovery"
    );
    await page.goto(zeroResults);
    expect((await response).status()).toBe(group === 0 ? 200 : 503);
    await expect(page.getByText("別のキーワードや絞り込み条件をお試しください。")).toBeVisible();
    await expect(page.getByRole("navigation", { name: "カテゴリから探し直す" })).toHaveCount(0);
    await page.getByRole("link", { name: "すべての商品を見る" }).click();
    await expect(page).toHaveURL("/products");
  });
}

test("B群は0件のときだけ割り付けられ、キーワードと並び順を残して探し直せる", async ({ page }) => {
  const requests: unknown[] = [];
  page.on("request", (request) => {
    if (request.url().endsWith("/api/assignment")) requests.push(request.postDataJSON());
  });
  await assign(page, 1);
  await page.goto("/products?category=kitchen&max=1500");
  await expect(page.getByText("0件の商品")).toBeVisible();
  await page.goto("/search?q=コップ&category=kitchen&stock=1&sort=price-asc");
  await expect(page.getByText("1件の商品")).toBeVisible();
  expect(requests).toHaveLength(0);

  await page.getByRole("combobox", { name: "価格" }).selectOption("1500");
  await page.getByRole("link", { name: "絞り込みを解除して2件を見る" }).click();
  await expect(page.getByText("2件の商品")).toBeVisible();
  await expect(page.getByRole("textbox", { name: "商品を検索" })).toHaveValue("コップ");
  await expect(page.getByRole("combobox", { name: "並び順" })).toHaveValue("price-asc");
  await expect(page.getByRole("combobox", { name: "カテゴリ" })).toHaveValue("");
  await expect(page.getByRole("combobox", { name: "価格" })).toHaveValue("");
  await expect(page.getByRole("checkbox", { name: "在庫ありのみ" })).not.toBeChecked();
  expect(requests).toEqual([{ user_id: expect.stringMatching(/\S/), placement: "search-recovery" }]);
  await page.getByRole("link", { name: "白釉のマグカップ" }).click();
  await expect(page.getByRole("button", { name: "カートに入れる" })).toBeEnabled();
});

test.describe("スマートフォン", () => {
  test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });

  test("B群でキーワード自体に一致がなければカテゴリから探し直せる", async ({ page }) => {
    await assign(page, 1);
    await page.goto("/search?q=椅子&max=1500");
    const categories = page.getByRole("navigation", { name: "カテゴリから探し直す" });
    await expect(categories.getByRole("link")).toHaveCount(3);
    await expect(page.getByRole("link", { name: /絞り込みを解除/ })).toHaveCount(0);
    await categories.getByRole("link", { name: "文具" }).click();
    await expect(page).toHaveURL("/products?category=stationery");
    await expect(page.getByRole("link", { name: "布張りのA5ノート" })).toBeVisible();
  });
});
