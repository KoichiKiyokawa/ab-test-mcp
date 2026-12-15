import { expect, test, type Page } from "@playwright/test";

const assignmentURL = "**/api/assignment";
const guide = "注文番号や購入した商品、配送予定は後から確認できます。次回はこのブラウザでログインし、ページ下部の「注文履歴」を開いてください。";

async function mockAssignments(page: Page, group: 0 | 1 | "unavailable") {
  const requests: { placement: string; user_id: string }[] = [];
  await page.route(assignmentURL, async (route) => {
    requests.push(route.request().postDataJSON());
    if (group === "unavailable") {
      await route.fulfill({ status: 503, json: { error: "assignment unavailable" } });
    } else {
      await route.fulfill({ json: { experiment_id: "receipt-return-demo", group } });
    }
  });
  return requests;
}

async function signIn(page: Page) {
  await page.goto("/login");
  await page.getByRole("button", { name: "デモ会員でログイン" }).click();
  await expect(page.getByRole("heading", { name: "注文履歴", exact: true, level: 1 })).toBeVisible();
}

async function openCheckout(page: Page) {
  await page.goto("/products/mug");
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await page.getByRole("link", { name: "カートを見る" }).click();
  await page.getByRole("link", { name: "購入手続きへ" }).click();
  await expect(page.getByRole("heading", { name: "購入手続き" })).toBeVisible();
}

async function placeMemberOrder(page: Page, group: 0 | 1 | "unavailable") {
  const requests = await mockAssignments(page, group);
  await signIn(page);
  await openCheckout(page);
  expect(requests).toHaveLength(0);
  const response = page.waitForResponse(assignmentURL);
  await page.getByRole("button", { name: "注文を確定する" }).click();
  await response;
  await expect(page.getByRole("heading", { name: "ご注文を受け付けました" })).toBeVisible();
  expect(requests).toEqual([{ placement: "receipt-return", user_id: expect.stringMatching(/\S/) }]);
  return requests;
}

for (const group of [0, 1, "unavailable"] as const) {
  const label = group === 1 ? "Bで再訪方法を案内する" : group === 0 ? "Aで現行画面を保つ" : "配信失敗時も現行画面を保つ";
  test(`会員の注文完了後に${label}`, async ({ page }) => {
    const requests = await placeMemberOrder(page, group);
    const orderNumber = await page.getByText(/^HD-[A-F0-9]{8}$/).innerText();
    const historyLink = page.getByRole("link", { name: "注文履歴を見る" });
    await expect(historyLink).toBeVisible();
    if (group === 1) {
      await expect(page.getByText(guide)).toBeVisible();
      await page.reload();
      await expect(page.getByText(guide)).toBeVisible();
      expect(requests).toHaveLength(2);
      expect(requests[1]).toEqual(requests[0]);
      await page.getByRole("link", { name: "買い物を続ける" }).click();
      await expect(page).toHaveURL(/\/products$/);
      await page.getByRole("navigation", { name: "フッター" }).getByRole("link", { name: "注文履歴" }).click();
    } else {
      await expect(page.getByText(guide)).toHaveCount(0);
      await historyLink.click();
    }
    await expect(page.getByRole("heading", { name: orderNumber })).toBeVisible();
    await expect(page.getByText("白釉のマグカップ × 1")).toBeVisible();
    await expect(page.getByText("ご注文から2〜4日（デモ）")).toBeVisible();
    await expect(page.getByText(guide)).toHaveCount(0);
    expect(requests).toHaveLength(group === 1 ? 2 : 1);
  });
}

test("ゲストの注文はログイン後に開いても割り付けない", async ({ page }) => {
  const requests = await mockAssignments(page, 1);
  await openCheckout(page);
  await page.getByRole("textbox", { name: "メールアドレス" }).fill("guest@example.com");
  await page.getByRole("textbox", { name: "お名前" }).fill("佐藤 テスト");
  await page.getByRole("textbox", { name: "郵便番号" }).fill("100-0000");
  await page.getByRole("textbox", { name: "住所" }).fill("東京都千代田区 0-0-0（デモ）");
  await page.getByRole("button", { name: "注文を確定する" }).click();
  const receipt = page.getByRole("heading", { name: "ご注文を受け付けました" });
  await expect(receipt).toBeVisible();
  await expect(page.getByText(guide)).toHaveCount(0);
  const url = page.url();
  await signIn(page);
  await page.goto(url);
  await expect(receipt).toBeVisible();
  await expect(page.getByText(guide)).toHaveCount(0);
  expect(requests).toHaveLength(0);
});

test("別の会員が注文完了画面を開いても割り付けない", async ({ page }) => {
  const requests = await placeMemberOrder(page, 1);
  await expect(page.getByText(guide)).toBeVisible();
  const url = page.url();
  await page.getByRole("link", { name: "注文履歴を見る" }).click();
  await page.getByRole("button", { name: "ログアウト" }).click();
  await page.getByRole("link", { name: "新規会員登録" }).click();
  await page.getByRole("textbox", { name: "お名前" }).fill("別の会員");
  await page.getByRole("textbox", { name: "メールアドレス" }).fill("another@example.com");
  await page.getByRole("button", { name: "会員登録する" }).click();
  await expect(page.getByText("別の会員 様")).toBeVisible();
  await page.goto(url);
  await expect(page.getByRole("heading", { name: "注文が見つかりませんでした" })).toBeVisible();
  await expect(page.getByText(guide)).toHaveCount(0);
  expect(requests).toHaveLength(1);
});
