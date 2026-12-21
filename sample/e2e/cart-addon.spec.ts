import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { expect, test, type Page } from "@playwright/test";

const placement = "cart-free-shipping-addon";

function localDB(sql: string) {
  const output = execFileSync("pnpm", ["exec", "void", "db", "execute", "--json", sql], { encoding: "utf8" });
  return JSON.parse(output)[0].results;
}

async function addMugToCart(page: Page, quantity: string) {
  await page.goto("/products/mug");
  await page.getByRole("combobox", { name: "数量" }).selectOption(quantity);
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await expect(page.getByRole("status")).toContainText(`${quantity}点をカートに入れました。`);
  await page.getByRole("link", { name: "カートを見る" }).click();
  await expect(page.getByRole("heading", { name: "カート" })).toBeVisible();
}

test.describe.configure({ mode: "serial" });
test.use({ viewport: { width: 1280, height: 900 } });

test("群0では現行のカート画面を表示し、群1では送料無料に向けた買い足し商品をその場で追加できる", async ({ browser }) => {
  // 群0（現行版）
  const contextA = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  const pageA = await contextA.newPage();
  const requestsA: Array<{ user_id: string; placement?: string }> = [];
  await pageA.route("**/api/assignment", async (route) => {
    const body = route.request().postDataJSON();
    requestsA.push(body);
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ experiment_id: "exp12-mock", group: 0 }),
    });
  });

  await addMugToCart(pageA, "2");
  await expect.poll(() => requestsA.some((req) => req.placement === placement)).toBe(true);
  await expect(pageA.getByRole("region", { name: "送料無料に向けた買い足しおすすめ" })).toHaveCount(0);
  const summaryA = pageA.getByRole("complementary", { name: "注文の概要" });
  await expect(summaryA.getByText("あと ￥1,040 で送料無料")).toBeVisible();
  await expect(summaryA.getByText("￥550", { exact: true })).toBeVisible();
  await contextA.close();

  // 群1（変更版）
  const contextB = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  const pageB = await contextB.newPage();
  await pageB.route("**/api/assignment", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ experiment_id: "exp12-mock", group: 1 }),
    });
  });

  await addMugToCart(pageB, "2");
  const addon = pageB.getByRole("region", { name: "送料無料に向けた買い足しおすすめ" });
  await expect(addon).toBeVisible();
  await expect(addon.getByRole("heading", { name: "あと ￥1,040 で送料無料・買い足しにおすすめ" })).toBeVisible();
  await expect(addon.getByRole("link", { name: "コットンのフェイスタオル" })).toBeVisible();
  await expect(addon.getByText("これで送料無料")).toHaveCount(3);

  await addon.getByRole("button", { name: "コットンのフェイスタオルをカートに追加" }).click();
  await expect(pageB.getByRole("status")).toContainText("コットンのフェイスタオルをカートに追加しました。送料無料の対象になりました。");
  await expect(addon).toHaveCount(0);

  const summaryB = pageB.getByRole("complementary", { name: "注文の概要" });
  await expect(summaryB.getByText("無料", { exact: true })).toBeVisible();
  await expect(summaryB.getByText("￥5,280", { exact: true })).toHaveCount(2);
  await summaryB.getByRole("link", { name: "購入手続きへ" }).click();
  await expect(pageB.getByRole("heading", { name: "購入手続き" })).toBeVisible();
  await contextB.close();
});

test("同じ訪問者には再読み込み後も同じ群を返し、D1の割り付けログと一致する", async ({ page }) => {
  const id = `exp12-e2e-${randomUUID()}`;
  localDB(`INSERT INTO ab_test_experiments (experiment_id, placement, salt, group_count, active, starts_at)
    VALUES ('${id}', '${placement}', lower(hex(randomblob(16))), 2, 1, 0)`);

  try {
    const firstResponsePromise = page.waitForResponse((res) =>
      res.url().endsWith("/api/assignment") && res.request().postDataJSON()?.placement === placement);
    await addMugToCart(page, "2");
    const firstResponse = await firstResponsePromise;
    expect(firstResponse.status()).toBe(200);
    const first = await firstResponse.json();
    expect(first.experiment_id).toBe(id);
    expect([0, 1]).toContain(first.group);

    const addon = page.getByRole("region", { name: "送料無料に向けた買い足しおすすめ" });
    await expect(addon).toHaveCount(first.group === 1 ? 1 : 0);

    const visitorId = await page.evaluate(() => localStorage.getItem("abflow-ec-visitor-id"));
    expect(visitorId).toBeTruthy();

    const secondResponsePromise = page.waitForResponse((res) =>
      res.url().endsWith("/api/assignment") && res.request().postDataJSON()?.placement === placement);
    await page.reload();
    const secondResponse = await secondResponsePromise;
    expect(await secondResponse.json()).toEqual(first);
    await expect(addon).toHaveCount(first.group === 1 ? 1 : 0);

    expect(localDB(`SELECT experiment_id, actual_group FROM ab_test_assignments
      WHERE experiment_id = '${id}' AND user_id = '${visitorId}'`))
      .toEqual([{ experiment_id: id, actual_group: first.group }]);
  } finally {
    localDB(`DELETE FROM ab_test_assignments WHERE experiment_id = '${id}';
      DELETE FROM ab_test_experiments WHERE experiment_id = '${id}';`);
  }
});

test("割り付けAPIが失敗したときは現行版を表示して購入手続きへ進める", async ({ page }) => {
  let intercepted = false;
  await page.route("**/api/assignment", async (route) => {
    if (route.request().postDataJSON()?.placement === placement) {
      intercepted = true;
      await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "unavailable" }) });
      return;
    }
    await route.continue();
  });

  await addMugToCart(page, "2");
  await expect.poll(() => intercepted).toBe(true);
  await expect(page.getByRole("region", { name: "送料無料に向けた買い足しおすすめ" })).toHaveCount(0);
  const summary = page.getByRole("complementary", { name: "注文の概要" });
  await expect(summary.getByText("あと ￥1,040 で送料無料")).toBeVisible();
  await summary.getByRole("link", { name: "購入手続きへ" }).click();
  await expect(page.getByRole("heading", { name: "購入手続き" })).toBeVisible();
});
