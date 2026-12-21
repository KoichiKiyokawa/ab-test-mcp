import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";

function localDB(sql: string) {
  const output = execFileSync("pnpm", ["exec", "void", "db", "execute", "--json", sql], { encoding: "utf8" });
  return JSON.parse(output)[0].results;
}

test.use({ viewport: { width: 1280, height: 900 } });

test("変更版（群1）では価格帯・在庫状況・送料無料目安を表示し、一覧や詳細へ遷移できる", async ({ page }) => {
  await page.route("**/api/assignment", async (route) => {
    const body = route.request().postDataJSON();
    if (body?.placement === "home-discovery-cues") {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ experiment_id: "exp-home-discovery-1", group: 1 }),
      });
      return;
    }
    await route.continue();
  });

  await page.goto("/");

  const recommended = page.getByRole("region", { name: "おすすめの商品" });
  await expect(recommended.getByText("￥5,000以上のご注文で送料無料・在庫のある商品は通常2〜4日で発送")).toBeVisible();
  await expect(recommended.getByRole("link", { name: /白釉のマグカップ/ })).toContainText("在庫あり");
  await expect(recommended.getByRole("link", { name: /白釉のマグカップ/ })).toContainText("あと￥3,020で送料無料");
  await expect(recommended.getByRole("link", { name: /ラタンの収納バスケット/ })).toContainText("残り5点");
  await expect(recommended.getByRole("link", { name: /ラタンの収納バスケット/ })).toContainText("あと￥1,700で送料無料");

  const categoriesSection = page.getByRole("region", { name: "カテゴリから探す" });
  await expect(categoriesSection.getByRole("link", { name: /キッチン/ })).toContainText("￥1,650〜￥2,860・在庫あり 2/3点");
  await expect(categoriesSection.getByRole("link", { name: /収納・生活雑貨/ })).toContainText("￥1,320〜￥3,300・在庫あり 2/2点");
  await expect(categoriesSection.getByRole("link", { name: /文具/ })).toContainText("￥1,540・在庫あり 1/1点");

  await categoriesSection.getByRole("link", { name: /キッチン/ }).click();
  await expect(page).toHaveURL(/\/products\?category=kitchen$/);
  await expect(page.getByRole("heading", { name: "キッチン" })).toBeVisible();
  await expect(page.getByText("3件の商品")).toBeVisible();

  await page.goto("/");
  await page.getByRole("region", { name: "おすすめの商品" }).getByRole("link", { name: /ラタンの収納バスケット/ }).click();
  await expect(page).toHaveURL(/\/products\/basket$/);
  await expect(page.getByRole("heading", { name: "ラタンの収納バスケット" })).toBeVisible();
});

test("現行版（群0）では追加情報を表示せず、従来どおり遷移できる", async ({ page }) => {
  await page.route("**/api/assignment", async (route) => {
    const body = route.request().postDataJSON();
    if (body?.placement === "home-discovery-cues") {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ experiment_id: "exp-home-discovery-0", group: 0 }),
      });
      return;
    }
    await route.continue();
  });

  await page.goto("/");

  await expect(page.getByText("￥5,000以上のご注文で送料無料・在庫のある商品は通常2〜4日で発送")).toHaveCount(0);
  await expect(page.getByText(/あと￥.*で送料無料/)).toHaveCount(0);
  await expect(page.getByText(/在庫あり \d+\/\d+点/)).toHaveCount(0);

  await page.getByRole("region", { name: "おすすめの商品" }).getByRole("link", { name: /白釉のマグカップ/ }).click();
  await expect(page).toHaveURL(/\/products\/mug$/);
  await expect(page.getByRole("heading", { name: "白釉のマグカップ" })).toBeVisible();
});

test("割り付け API が失敗しても現行版にフォールバックして操作できる", async ({ page }) => {
  await page.route("**/api/assignment", async (route) => {
    const body = route.request().postDataJSON();
    if (body?.placement === "home-discovery-cues") {
      await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "unavailable" }) });
      return;
    }
    await route.continue();
  });

  await page.goto("/");

  await expect(page.getByText("￥5,000以上のご注文で送料無料・在庫のある商品は通常2〜4日で発送")).toHaveCount(0);
  await expect(page.getByText(/あと￥.*で送料無料/)).toHaveCount(0);
  await expect(page.getByText(/在庫あり \d+\/\d+点/)).toHaveCount(0);

  await page.getByRole("region", { name: "カテゴリから探す" }).getByRole("link", { name: /文具/ }).click();
  await expect(page).toHaveURL(/\/products\?category=stationery$/);
  await expect(page.getByRole("heading", { name: "文具" })).toBeVisible();
});

test("同じ訪問者は再読み込みしても同じ群に割り付けられ表示が一貫する", async ({ page }) => {
  const id = `exp-home-discovery-${randomUUID()}`;
  localDB(`INSERT INTO ab_test_experiments (experiment_id, placement, salt, group_count, active, starts_at)
    VALUES ('${id}', 'home-discovery-cues', lower(hex(randomblob(16))), 2, 1, 0)`);
  try {
    const waitAssignment = () =>
      page.waitForResponse(async (response) => {
        if (!response.url().endsWith("/api/assignment") || response.request().method() !== "POST") return false;
        const body = response.request().postDataJSON();
        return body?.placement === "home-discovery-cues";
      });

    const firstResponsePromise = waitAssignment();
    await page.goto("/");
    const firstResponse = await firstResponsePromise;
    expect(firstResponse.status()).toBe(200);
    const firstPayload = await firstResponse.json();
    expect(firstPayload.experiment_id).toBe(id);
    expect([0, 1]).toContain(firstPayload.group);

    const note = page.getByText("￥5,000以上のご注文で送料無料・在庫のある商品は通常2〜4日で発送");
    if (firstPayload.group === 1) {
      await expect(note).toBeVisible();
    } else {
      await expect(note).toHaveCount(0);
    }

    const secondResponsePromise = waitAssignment();
    await page.reload();
    const secondResponse = await secondResponsePromise;
    expect(secondResponse.status()).toBe(200);
    const secondPayload = await secondResponse.json();
    expect(secondPayload).toEqual(firstPayload);

    if (secondPayload.group === 1) {
      await expect(note).toBeVisible();
    } else {
      await expect(note).toHaveCount(0);
    }

    const visitorId = await page.evaluate(() => localStorage.getItem("abflow-ec-visitor-id"));
    expect(visitorId).toBeTruthy();
    expect(
      localDB(`SELECT experiment_id, actual_group FROM ab_test_assignments WHERE experiment_id = '${id}' AND user_id = '${visitorId}'`)
    ).toEqual([{ experiment_id: id, actual_group: firstPayload.group }]);
  } finally {
    localDB(`DELETE FROM ab_test_assignments WHERE experiment_id = '${id}';
      DELETE FROM ab_test_experiments WHERE experiment_id = '${id}';`);
  }
});
