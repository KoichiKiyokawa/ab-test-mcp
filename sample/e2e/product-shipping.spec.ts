import { expect, test, type Page, type Request } from "@playwright/test";

function productAssignment(request: Request) {
  return request.url().endsWith("/api/assignment") && request.method() === "POST" &&
    request.postDataJSON().placement === "product-shipping";
}

async function openMug(page: Page, result: 0 | 1 | "unavailable") {
  await page.route("**/api/assignment", (route) => {
    if (!productAssignment(route.request())) return route.continue();
    if (result === "unavailable") return route.fulfill({ status: 503, json: { error: "assignment unavailable" } });
    return route.fulfill({ json: { experiment_id: "product-shipping-demo", group: result } });
  });
  const response = page.waitForResponse((res) => productAssignment(res.request()));
  await page.goto("/products/mug");
  const request = (await response).request();
  expect(request.postDataJSON().user_id).toMatch(/\S/);
}

for (const result of [0, "unavailable"] as const) {
  test(`${result === 0 ? "対照群" : "割り付けに失敗した場合"}は送料の予告を表示せず、従来どおり追加できる`, async ({ page }) => {
    await openMug(page, result);
    await expect(page.getByText(/この商品を.*点追加すると/)).toHaveCount(0);
    await page.getByRole("button", { name: "カートに入れる" }).click();
    await expect(page.getByRole("status")).toContainText("1点をカートに入れました。");
    await expect(page.getByText(/この商品を.*点追加すると/)).toHaveCount(0);
  });
}

test("施策群は数量とカート内の商品に応じて追加後の送料を確認できる", async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await openMug(page, 1);
  const estimate = page.getByText(/この商品を.*点追加すると/);
  await expect(estimate).toContainText("商品合計は￥1,980です。送料￥550（あと￥3,020で送料無料）");
  const quantity = page.getByRole("combobox", { name: "数量" });
  await quantity.selectOption("3");
  await expect(estimate).toContainText("3点追加すると、商品合計は￥5,940です。送料無料（商品合計￥5,000以上）");
  await quantity.selectOption("1");
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await expect(estimate).toContainText("商品合計は￥3,960です。送料￥550（あと￥1,040で送料無料）");

  await page.goto("/products/tray");
  await expect(estimate).toContainText("商品合計は￥4,840です。送料￥550（あと￥160で送料無料）");
  await quantity.selectOption("2");
  await expect(estimate).toContainText("商品合計は￥7,700です。送料無料");
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await page.getByRole("link", { name: "カートを見る" }).click();
  const summary = page.getByRole("complementary", { name: "注文の概要" });
  await expect(summary.getByText("無料", { exact: true })).toBeVisible();
  await expect(summary.getByText("￥7,700", { exact: true })).toHaveCount(2);
});

test("在庫をすべてカートに入れると、次の追加を想定した送料は表示しない", async ({ page }) => {
  await openMug(page, 1);
  const estimate = page.getByText(/この商品を.*点追加すると/);
  await expect(estimate).toBeVisible();
  await page.getByRole("combobox", { name: "数量" }).selectOption("12");
  const add = page.getByRole("button", { name: "カートに入れる" });
  await add.click();
  await expect(add).toBeDisabled();
  await expect(estimate).toHaveCount(0);
  await expect(page.getByRole("link", { name: "カートを見る" })).toBeVisible();
});

test("在庫のない商品は割り付けず、追加後の送料も表示しない", async ({ page }) => {
  const assignments: string[] = [];
  page.on("request", (request) => {
    if (productAssignment(request)) assignments.push(request.url());
  });
  await page.goto("/products/glass");
  await expect(page.getByRole("button", { name: "カートに入れる" })).toBeDisabled();
  await expect(page.getByText(/この商品を.*点追加すると/)).toHaveCount(0);
  expect(assignments).toHaveLength(0);
});
