import { expect, test, type Page, type Request } from "@playwright/test";

test.use({ viewport: { width: 375, height: 812 }, isMobile: true, hasTouch: true });

function isCheckoutAssignment(request: Request) {
  return request.url().endsWith("/api/assignment") && request.postDataJSON()?.placement === "checkout-total";
}

async function addMugs(page: Page, quantity: number) {
  await page.goto("/products/mug");
  await page.getByRole("combobox", { name: "数量" }).selectOption(String(quantity));
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await page.getByRole("link", { name: "カートを見る" }).click();
}

async function openCheckout(page: Page, group: 0 | 1 | "unavailable", quantity = 2) {
  const visitors: string[] = [];
  await page.route("**/api/assignment", async (route) => {
    if (!isCheckoutAssignment(route.request())) return route.continue();
    const { user_id } = route.request().postDataJSON();
    expect(user_id).toBeTruthy();
    visitors.push(user_id);
    if (group === "unavailable") return route.fulfill({ status: 503 });
    await route.fulfill({ json: { experiment_id: "checkout-total-demo", group } });
  });
  await addMugs(page, quantity);
  expect(visitors).toHaveLength(0);
  const assigned = page.waitForResponse((response) => isCheckoutAssignment(response.request()));
  await page.getByRole("link", { name: "購入手続きへ" }).click();
  await (await assigned).finished();
  return visitors;
}

const submit = (page: Page) => page.getByRole("button", { name: "注文を確定する" });

test("空のカートで購入手続きを開いても割り付けない", async ({ page }) => {
  const requests: Request[] = [];
  page.on("request", (request) => {
    if (isCheckoutAssignment(request)) requests.push(request);
  });
  await page.goto("/checkout");
  await expect(page.getByText("カートに商品が入っていません")).toBeVisible();
  await expect(submit(page)).toHaveCount(0);
  expect(requests).toHaveLength(0);
});

for (const group of [0, 1, "unavailable"] as const) {
  const name = group === 0 ? "A群" : group === 1 ? "B群" : "配信失敗時";
  test(`${name}のゲストが送料込みの金額で注文できる`, async ({ page }) => {
    const visitors = await openCheckout(page, group);
    const summary = page.getByRole("complementary", { name: "注文の概要" });
    await expect(summary.getByText("￥550")).toBeVisible();
    await expect(summary.getByText("￥4,510")).toBeVisible();
    await page.getByRole("textbox", { name: "メールアドレス" }).fill("guest@example.com");
    await page.getByRole("textbox", { name: "お名前" }).fill("佐藤 テスト");
    await page.getByRole("textbox", { name: "郵便番号" }).fill("100-0000");
    await page.getByRole("textbox", { name: "住所" }).fill("東京都千代田区 0-0-0（デモ）");

    const total = page.locator(".checkout-form dl");
    if (group === 1) {
      await expect(total.getByText("税込・送料込み")).toBeVisible();
      await expect(total.getByText("￥4,510")).toBeVisible();
      await expect(page.locator(".checkout-form dl + button")).toHaveText("注文を確定する");
    } else {
      await expect(total).toHaveCount(0);
    }

    await submit(page).click();
    await expect(page.getByRole("heading", { name: "ご注文を受け付けました" })).toBeVisible();
    await expect(page.getByText("￥4,510")).toBeVisible();
    expect(visitors).toHaveLength(1);
  });
}

test("B群でログイン後も同じ訪問者として送料無料の合計を表示する", async ({ page }) => {
  const visitors = await openCheckout(page, 1, 3);
  const total = page.locator(".checkout-form dl");
  await expect(total.getByText("税込・送料無料")).toBeVisible();
  await page.getByRole("main").getByRole("link", { name: "ログイン" }).click();
  await page.getByRole("button", { name: "デモ会員でログイン" }).click();
  await expect(total.getByText("税込・送料無料")).toBeVisible();
  await expect(total.getByText("￥5,940")).toBeVisible();
  expect(visitors).toHaveLength(2);
  expect(visitors[1]).toBe(visitors[0]);
  await submit(page).click();
  await expect(page.getByRole("heading", { name: "ご注文を受け付けました" })).toBeVisible();
  await expect(page.getByText("無料", { exact: true })).toBeVisible();
  await expect(page.locator(".total-line dd")).toHaveText("￥5,940");
});
