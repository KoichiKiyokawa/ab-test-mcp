import { expect, test, type Page } from "@playwright/test";

const heading = "同じカテゴリの在庫がある商品";
const mug = "白釉のマグカップ";
const tray = "オークの木製トレー";

async function openGlass(page: Page, group: 0 | 1 | "error") {
  await page.route("**/api/assignment", (route) => group === "error"
    ? route.fulfill({ status: 503, json: { error: "assignment unavailable" } })
    : route.fulfill({ json: { experiment_id: "stock-alternatives-demo", group } }));
  const assignment = page.waitForResponse("**/api/assignment");
  await page.goto("/products/glass");
  const response = await assignment;
  expect(response.request().postDataJSON()).toEqual({ placement: "stock-alternatives", user_id: expect.any(String) });
  await response.finished();
  await expect(page.getByRole("heading", { name: "琥珀色のリブグラス" })).toBeVisible();
  await expect(page.getByRole("button", { name: "カートに入れる" })).toBeDisabled();
}

for (const group of [0, "error"] as const) {
  test(`${group === 0 ? "A群" : "API失敗時"}は欠品時の表示を維持する`, async ({ page }) => {
    await openGlass(page, group);
    await expect(page.getByText("在庫なし", { exact: true })).toBeVisible();
    await expect(page.getByRole("heading", { name: heading })).toHaveCount(0);
    await expect(page.getByRole("link", { name: mug })).toHaveCount(0);
  });
}

test("B群では同じカテゴリの代替品から商品詳細を開き、カートに追加できる", async ({ page }) => {
  await openGlass(page, 1);
  const choices = page.getByRole("region", { name: heading });
  await expect(choices.getByRole("link")).toHaveCount(2);
  await expect(choices.getByRole("link", { name: tray })).toHaveAttribute("href", "/products/tray");
  await choices.getByRole("link", { name: mug }).click();
  await expect(page.getByRole("heading", { name: mug, level: 1 })).toBeVisible();
  await expect(choices).toHaveCount(0);
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await page.getByRole("link", { name: "カートを見る" }).click();
  await expect(page.getByRole("region", { name: "カート内の商品" }).getByRole("link", { name: mug })).toBeVisible();
  await expect(page.getByRole("link", { name: "カート 1点" })).toBeVisible();
});

test("B群では在庫分がすべてカートに入っている商品を案内しない", async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem("abflow-ec-sample-v1", JSON.stringify({
    cart: [{ id: "mug", quantity: 12 }], members: [], memberId: null, orders: [],
  })));
  await openGlass(page, 1);
  const choices = page.getByRole("region", { name: heading });
  await expect(choices.getByRole("link")).toHaveCount(1);
  await expect(choices.getByRole("link", { name: tray })).toBeVisible();
});

test("在庫のある商品と購入可能な代替品のない欠品商品では割り付けを依頼しない", async ({ page }) => {
  const requests: string[] = [];
  await page.route("**/api/assignment", (route) => {
    requests.push(route.request().url());
    return route.fulfill({ json: { experiment_id: "stock-alternatives-demo", group: 1 } });
  });
  await page.goto("/products/mug");
  await expect(page.getByRole("button", { name: "カートに入れる" })).toBeEnabled();
  await expect(page.getByRole("heading", { name: heading })).toHaveCount(0);
  for (const id of ["mug", "glass"]) {
    const cart = [{ id: "mug", quantity: 12 }];
    if (id === "glass") cart.push({ id: "tray", quantity: 8 });
    await page.evaluate((cart) => localStorage.setItem("abflow-ec-sample-v1", JSON.stringify({
      cart, members: [], memberId: null, orders: [],
    })), cart);
    await page.goto(`/products/${id}`);
    await expect(page.getByRole("button", { name: "カートに入れる" })).toBeDisabled();
    await expect(page.getByRole("heading", { name: heading })).toHaveCount(0);
  }
  expect(requests).toEqual([]);
});
