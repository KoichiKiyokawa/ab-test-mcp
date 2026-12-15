import { expect, test, type Page } from "@playwright/test";

const guestLink = "ゲストとして購入手続きへ";

async function openCheckout(page: Page) {
  await page.goto("/products/mug");
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await page.getByRole("link", { name: "カートを見る" }).click();
  await page.getByRole("link", { name: "購入手続きへ" }).click();
}

async function assign(page: Page, group: 0 | 1 | "error") {
  const placements: string[] = [];
  await page.context().route("**/api/assignment", (route) => {
    placements.push(route.request().postDataJSON().placement);
    return route.fulfill(group === "error"
      ? { status: 503, json: { error: "assignment unavailable" } }
      : { json: { experiment_id: "guest-path-demo", group } });
  });
  return placements;
}

for (const group of [0, 1, "error"] as const) {
  const name = group === 1 ? "B群は案内からゲスト注文できる" :
    group === 0 ? "A群は従来どおりログインして注文できる" : "API障害時もA群と同じ画面で注文できる";
  test(name, async ({ page }) => {
    const placements = await assign(page, group);
    await openCheckout(page);
    expect(placements).toEqual([]);
    const assigned = page.waitForResponse("**/api/assignment");
    await page.getByRole("main").getByRole("link", { name: "ログイン" }).click();
    await (await assigned).finished();
    await expect(page.getByRole("heading", { name: "ログイン", exact: true })).toBeVisible();
    const demo = page.getByRole("button", { name: "デモ会員でログイン" });
    await expect(demo).toBeVisible();
    const guest = page.getByRole("link", { name: guestLink });
    if (group === 1) {
      await expect(page.getByText("ログインせずに購入できます")).toBeVisible();
      await guest.click();
      await page.getByRole("textbox", { name: "メールアドレス" }).fill("guest@example.com");
      await page.getByRole("textbox", { name: "お名前" }).fill("佐藤 テスト");
      await page.getByRole("textbox", { name: "郵便番号" }).fill("100-0000");
      await page.getByRole("textbox", { name: "住所" }).fill("東京都千代田区 0-0-0（デモ）");
    } else {
      await expect(guest).toHaveCount(0);
      await expect(page.getByText("ログインせずに購入できます")).toHaveCount(0);
      await demo.click();
    }
    await page.getByRole("button", { name: "注文を確定する" }).click();
    await expect(page.getByRole("heading", { name: "ご注文を受け付けました" })).toBeVisible();
    await expect(page.getByText("白釉のマグカップ × 1")).toBeVisible();
    await expect(page.getByRole("link", { name: "注文履歴を見る" })).toHaveCount(group === 1 ? 0 : 1);
    expect(placements).toEqual(["guest-path"]);
  });
}

test("購入手続きから別タブで開いたB群の画面でもログインして注文できる", async ({ page, context }) => {
  const placements = await assign(page, 1);
  await openCheckout(page);
  const popup = context.waitForEvent("page");
  await page.getByRole("main").getByRole("link", { name: "ログイン" }).click({ button: "middle" });
  const login = await popup;
  await expect(login.getByRole("link", { name: guestLink })).toBeVisible();
  await login.getByRole("button", { name: "デモ会員でログイン" }).click();
  await login.getByRole("button", { name: "注文を確定する" }).click();
  await expect(login.getByRole("link", { name: "注文履歴を見る" })).toBeVisible();
  expect(placements).toEqual(["guest-path"]);
});

test("カートに商品があっても通常のログインや会員登録、URLの直接入力では割り付けない", async ({ page }) => {
  const placements = await assign(page, 1);
  await openCheckout(page);
  for (const path of ["/login", "/signup?next=checkout", "/login?next=checkout"]) {
    await page.goto(path);
    await expect(page.getByRole("textbox", { name: "メールアドレス" })).toBeVisible();
    await expect(page.getByRole("link", { name: guestLink })).toHaveCount(0);
  }
  expect(placements).toEqual([]);
});

for (const change of ["カートを空にした", "ログインした"] as const) {
  test(`別タブで${change}場合、購入手続きから戻ったログイン画面で再割り付けしない`, async ({ page, context }) => {
    const placements = await assign(page, 1);
    await openCheckout(page);
    await page.getByRole("main").getByRole("link", { name: "ログイン" }).click();
    const guest = page.getByRole("link", { name: guestLink });
    await expect(guest).toBeVisible();
    const other = await context.newPage();
    if (change === "カートを空にした") {
      await other.goto("/cart");
      await other.getByRole("button", { name: "白釉のマグカップを削除" }).click();
      await expect(other.getByRole("link", { name: "カート 0点" })).toBeVisible();
    } else {
      await other.goto("/login");
      await other.getByRole("button", { name: "デモ会員でログイン" }).click();
      await expect(other.getByRole("heading", { name: "注文履歴", exact: true })).toBeVisible();
    }
    await page.reload();
    await expect(page.getByRole("button", { name: "デモ会員でログイン" })).toBeVisible();
    await expect(guest).toHaveCount(0);
    expect(placements).toEqual(["guest-path"]);
  });
}
