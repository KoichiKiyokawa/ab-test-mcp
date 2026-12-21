import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";

test.use({ viewport: { width: 1280, height: 900 } });

function localDB(sql: string) {
  const output = execFileSync("pnpm", ["exec", "void", "db", "execute", "--json", sql], { encoding: "utf8" });
  return JSON.parse(output)[0].results;
}

test("群0（現行版）では従来の絞り込みバーを表示して絞り込みできる", async ({ page }) => {
  await page.route("**/api/assignment", async (route) => {
    const body = route.request().postDataJSON();
    if (body?.placement === "catalog-filters") {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ experiment_id: "exp15-test", group: 0 }),
      });
      return;
    }
    await route.continue();
  });

  await page.goto("/products");
  await expect(page.getByRole("region", { name: "絞り込みと並び替え" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "条件をすべて解除" })).toHaveCount(0);

  await page.getByRole("combobox", { name: "カテゴリ", exact: true }).selectOption("kitchen");
  await page.getByRole("checkbox", { name: "在庫ありのみ" }).check();
  await expect(page.getByText("2件の商品")).toBeVisible();
  await expect(page.getByRole("list", { name: "適用中の条件" })).toHaveCount(0);
});

test("群1（変更版）では適用中条件の可視化と個別解除・一括解除ができる", async ({ page }) => {
  await page.route("**/api/assignment", async (route) => {
    const body = route.request().postDataJSON();
    if (body?.placement === "catalog-filters") {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ experiment_id: "exp15-test", group: 1 }),
      });
      return;
    }
    await route.continue();
  });

  await page.goto("/products");
  const panel = page.getByRole("region", { name: "絞り込みと並び替え" });
  await expect(panel).toBeVisible();
  await expect(panel.getByText("条件なし", { exact: true })).toBeVisible();
  await expect(panel.getByRole("button", { name: "条件をすべて解除" })).toHaveCount(0);

  await panel.getByRole("combobox", { name: "カテゴリ", exact: true }).selectOption("kitchen");
  await panel.getByRole("combobox", { name: "価格", exact: true }).selectOption("2000");
  await panel.getByRole("checkbox", { name: "在庫ありのみ" }).check();
  await panel.getByRole("combobox", { name: "並び順", exact: true }).selectOption("price-asc");

  await expect(panel.getByText("適用中 4件", { exact: true })).toBeVisible();
  await expect(page.getByText("1件の商品")).toBeVisible();
  const activeList = panel.getByRole("list", { name: "適用中の条件" });
  await expect(activeList.getByRole("button", { name: "カテゴリ: キッチンを解除" })).toBeVisible();
  await expect(activeList.getByRole("button", { name: "価格: 2,000円以下を解除" })).toBeVisible();
  await expect(activeList.getByRole("button", { name: "在庫ありのみを解除" })).toBeVisible();
  await expect(activeList.getByRole("button", { name: "並び順: 価格の低い順を解除" })).toBeVisible();

  await activeList.getByRole("button", { name: "在庫ありのみを解除" }).click();
  await expect(panel.getByText("適用中 3件", { exact: true })).toBeVisible();
  await expect(page.getByText("2件の商品")).toBeVisible();
  await expect(panel.getByRole("checkbox", { name: "在庫ありのみ" })).not.toBeChecked();

  await panel.getByRole("button", { name: "条件をすべて解除" }).click();
  await expect(panel.getByText("条件なし", { exact: true })).toBeVisible();
  await expect(page.getByText("6件の商品")).toBeVisible();

  await page.goto("/search?q=コップ&max=2000&stock=1");
  await expect(panel.getByText("適用中 2件", { exact: true })).toBeVisible();
  await expect(page.getByText("1件の商品")).toBeVisible();
  await panel.getByRole("button", { name: "条件をすべて解除" }).click();
  await expect(page).toHaveURL(/\/search\?q=/);
  await expect(page.getByText("「コップ」に一致する商品")).toBeVisible();
  await expect(page.getByText("2件の商品")).toBeVisible();
  await expect(panel.getByText("条件なし", { exact: true })).toBeVisible();
});

test("同じ訪問者には再読み込みや画面遷移でも同じ群を割り付ける", async ({ page }) => {
  const id = `exp15-${randomUUID()}`;
  const visitorId = `visitor-${randomUUID()}`;
  localDB(`INSERT INTO ab_test_experiments (experiment_id, placement, salt, group_count, active, starts_at)
    VALUES ('${id}', 'catalog-filters', lower(hex(randomblob(16))), 2, 1, 0)`);
  try {
    await page.addInitScript((vid) => {
      localStorage.setItem("abflow-ec-visitor-id", vid);
    }, visitorId);

    const firstResponsePromise = page.waitForResponse(
      (res) => res.url().includes("/api/assignment") && res.request().postDataJSON()?.placement === "catalog-filters",
    );
    await page.goto("/products");
    const first = await (await firstResponsePromise).json();
    expect(first.experiment_id).toBe(id);
    expect([0, 1]).toContain(first.group);

    if (first.group === 1) {
      await expect(page.getByRole("region", { name: "絞り込みと並び替え" })).toBeVisible();
    } else {
      await expect(page.getByRole("region", { name: "絞り込みと並び替え" })).toHaveCount(0);
    }

    const secondResponsePromise = page.waitForResponse(
      (res) => res.url().includes("/api/assignment") && res.request().postDataJSON()?.placement === "catalog-filters",
    );
    await page.goto("/search?q=コップ");
    const second = await (await secondResponsePromise).json();
    expect(second).toEqual(first);

    if (first.group === 1) {
      await expect(page.getByRole("region", { name: "絞り込みと並び替え" })).toBeVisible();
    } else {
      await expect(page.getByRole("region", { name: "絞り込みと並び替え" })).toHaveCount(0);
    }

    const rows = localDB(`SELECT experiment_id, actual_group FROM ab_test_assignments WHERE experiment_id = '${id}' AND user_id = '${visitorId}'`);
    expect(rows).toEqual([{ experiment_id: id, actual_group: first.group }]);
  } finally {
    localDB(`DELETE FROM ab_test_assignments WHERE experiment_id = '${id}';
      DELETE FROM ab_test_experiments WHERE experiment_id = '${id}';`);
  }
});

test("割り付けAPIが失敗したときは現行版へフォールバックする", async ({ page }) => {
  await page.route("**/api/assignment", async (route) => {
    const body = route.request().postDataJSON();
    if (body?.placement === "catalog-filters") {
      await route.fulfill({ status: 500, body: "Internal Server Error" });
      return;
    }
    await route.continue();
  });

  await page.goto("/products");
  await expect(page.getByRole("region", { name: "絞り込みと並び替え" })).toHaveCount(0);
  await page.getByRole("combobox", { name: "価格", exact: true }).selectOption("1500");
  await expect(page.getByText("1件の商品")).toBeVisible();
});
