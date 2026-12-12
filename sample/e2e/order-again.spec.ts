import { devices, expect, type Page, test } from "@playwright/test";
import type { Order } from "../src/shop";

test.use({ ...devices["Pixel 7"] });

function order(id: string, memberId: string | null, lines: Order["lines"]): Order {
  const subtotal = lines.reduce((sum, line) => sum + line.price * line.quantity, 0);
  return {
    id, memberId, lines, subtotal, date: "2026-11-01T00:00:00.000Z",
    shipping: subtotal >= 5000 ? 0 : 550, payment: "カード（デモ）",
  };
}

const oldMug = { id: "mug", name: "旧商品名のマグ", quantity: 1, price: 1500 };
const history = [
  order("abcd1234", "demo", [oldMug]),
  order("abcd1235", "demo", [
    oldMug,
    { id: "basket", name: "ラタンの収納バスケット", quantity: 5, price: 3300 },
    { id: "retired", name: "販売終了の皿", quantity: 1, price: 990 },
  ]),
  order("abcd1236", "other", [{ id: "notebook", name: "布張りのA5ノート", quantity: 1, price: 1540 }]),
  order("abcd1237", null, [{ id: "towel", name: "コットンのフェイスタオル", quantity: 1, price: 1320 }]),
];

async function prepare(page: Page, group: 0 | 1 | "error", memberId: string | null = "demo", cart: { id: string; quantity: number }[] = []) {
  await page.addInitScript((data) => {
    const key = "abflow-ec-sample-v1";
    if (!localStorage.getItem(key)) localStorage.setItem(key, JSON.stringify(data));
  }, {
    memberId, orders: history, cart,
    members: [
      { id: "demo", name: "山田 花子", email: "hanako@example.com" },
      { id: "new", name: "新規 会員", email: "new@example.com" },
      { id: "other", name: "別の 会員", email: "other@example.com" },
    ],
  });
  const requests: { placement: string; user_id: string }[] = [];
  await page.route("**/api/assignment", async (route) => {
    requests.push(route.request().postDataJSON());
    if (group === "error") await route.fulfill({ status: 503, json: { error: "unavailable" } });
    else await route.fulfill({ json: { experiment_id: "order-again-demo", group } });
  });
  return requests;
}

test("B は本人が再購入できる商品だけを重複なく表示し、現在の価格で再注文できる", async ({ page }) => {
  const requests = await prepare(page, 1);
  await page.goto("/account/orders");
  const products = page.getByRole("region", { name: "もう一度購入する" });
  const mug = products.getByRole("link", { name: /白釉のマグカップ/ });
  await expect(products.getByRole("link")).toHaveCount(1);
  await expect(mug).toContainText("1,980");
  await expect(page.getByText("旧商品名のマグ × 1")).toHaveCount(2);
  await expect(page.getByText("ラタンの収納バスケット × 5")).toBeVisible();
  await expect(page.getByText("販売終了の皿 × 1")).toBeVisible();
  await expect(page.getByText(/布張りのA5ノート|コットンのフェイスタオル/)).toHaveCount(0);
  await page.reload();
  await expect(mug).toBeVisible();
  expect(requests).toHaveLength(2);
  expect(requests[0]).toEqual({ placement: "order-again", user_id: expect.stringMatching(/\S/) });
  expect(requests[1]).toEqual(requests[0]);
  await mug.click();
  await expect(page).toHaveURL(/\/products\/mug$/);
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await page.getByRole("link", { name: "カートを見る" }).click();
  await page.getByRole("link", { name: "購入手続きへ" }).click();
  await page.getByRole("button", { name: "注文を確定する" }).click();
  await expect(page.getByRole("heading", { name: "ご注文を受け付けました" })).toBeVisible();
  await expect(page.getByText("白釉のマグカップ × 1")).toBeVisible();
  await expect(page.getByRole("listitem").filter({ hasText: "白釉のマグカップ" })).toContainText("1,980");
  await expect(products).toHaveCount(0);
  expect(requests).toHaveLength(2);
});

for (const group of [0, "error"] as const) {
  test(`${group === 0 ? "A は" : "配信失敗時は"}従来の注文履歴を表示し、ログアウトできる`, async ({ page }) => {
    const requests = await prepare(page, group);
    const response = page.waitForResponse("**/api/assignment");
    await page.goto("/account/orders");
    await (await response).finished();
    expect(requests[0]?.placement).toBe("order-again");
    await expect(page.getByRole("heading", { name: "HD-ABCD1234" })).toBeVisible();
    await expect(page.getByText("旧商品名のマグ × 1")).toHaveCount(2);
    await expect(page.getByRole("region", { name: "もう一度購入する" })).toHaveCount(0);
    await page.getByRole("button", { name: "ログアウト" }).click();
    await expect(page.getByRole("heading", { name: "ログイン" })).toBeVisible();
  });
}

for (const member of [null, "new"]) {
  test(`${member ? "購入履歴のない会員" : "ゲスト"}は他人の購入履歴があっても割り付けない`, async ({ page }) => {
    const requests = await prepare(page, 1, member);
    await page.goto("/account/orders");
    await expect(page.getByRole("heading", { name: member ? "注文履歴はまだありません" : "ログインしてください" })).toBeVisible();
    await expect(page.getByRole("region", { name: "もう一度購入する" })).toHaveCount(0);
    await expect(page.getByRole("heading", { name: /^HD-/ })).toHaveCount(0);
    expect(requests).toHaveLength(0);
  });
}

test("B でも残りの在庫がすべてカートにある場合は再購入欄を表示しない", async ({ page }) => {
  await prepare(page, 1, "demo", [{ id: "mug", quantity: 10 }]);
  const response = page.waitForResponse("**/api/assignment");
  await page.goto("/account/orders");
  await (await response).finished();
  await expect(page.getByRole("link", { name: "カート 10点" })).toBeVisible();
  await expect(page.getByRole("region", { name: "もう一度購入する" })).toHaveCount(0);
});
