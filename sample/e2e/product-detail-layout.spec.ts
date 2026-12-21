import { execFileSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";

const placement = "product-detail-layout";
const visitorKey = "abflow-ec-visitor-id";

function localDB(sql: string) {
  const output = execFileSync("pnpm", ["exec", "void", "db", "execute", "--json", sql], { encoding: "utf8" });
  return JSON.parse(output)[0].results;
}

function expectedGroup(salt: string, userId: string): 0 | 1 {
  const digest = createHash("sha256").update(`${salt}:${userId}`).digest();
  const bucket = (digest.readBigUInt64BE(0) >> 4n) % 10_000n;
  return Number((bucket * 2n) / 10_000n) === 1 ? 1 : 0;
}

function findVisitorForGroup(salt: string, target: 0 | 1): string {
  for (let i = 0; i < 10_000; i++) {
    const id = `e2e-${target}-${i}`;
    if (expectedGroup(salt, id) === target) return id;
  }
  throw new Error(`group ${target} visitor not found`);
}

test.describe("商品詳細ページの配置整理実験（product-detail-layout）", () => {
  test("群0（現行版）と群1（変更版）の表示・操作と、同じ訪問者の割り付け一貫性を確認する", async ({ browser }) => {
    const experimentId = `exp13-e2e-${randomUUID()}`;
    const salt = randomUUID().replaceAll("-", "");
    const controlVisitor = findVisitorForGroup(salt, 0);
    const treatmentVisitor = findVisitorForGroup(salt, 1);

    localDB(`INSERT INTO ab_test_experiments (experiment_id, placement, salt, group_count, active, starts_at)
      VALUES ('${experimentId}', '${placement}', '${salt}', 2, 1, 0)`);

    try {
      // 群0: 現行版
      const controlContext = await browser.newContext({ viewport: { width: 1280, height: 900 } });
      await controlContext.addInitScript(({ key, id }) => localStorage.setItem(key, id), {
        key: visitorKey,
        id: controlVisitor,
      });
      const controlPage = await controlContext.newPage();
      await controlPage.goto("/products/mug");
      await expect(controlPage.getByText("在庫あり・通常2〜4日で発送")).toBeVisible();
      await expect(controlPage.getByRole("region", { name: "購入オプション" })).toHaveCount(0);
      await expect(controlPage.getByRole("heading", { name: "商品の仕様" })).toHaveCount(0);

      await controlPage.getByRole("combobox", { name: "数量" }).selectOption("2");
      await controlPage.getByRole("button", { name: "カートに入れる" }).click();
      await expect(controlPage.getByRole("status")).toContainText("2点をカートに入れました。");
      await expect(controlPage.getByRole("link", { name: "カート 2点" })).toBeVisible();

      // 再読み込みしても群0のまま維持される
      await controlPage.reload();
      await expect(controlPage.getByText("在庫あり・通常2〜4日で発送")).toBeVisible();
      await expect(controlPage.getByRole("region", { name: "購入オプション" })).toHaveCount(0);
      await controlContext.close();

      // 群1: 変更版（購入パネル＋商品の仕様セクション）
      const treatmentContext = await browser.newContext({ viewport: { width: 1280, height: 900 } });
      await treatmentContext.addInitScript(({ key, id }) => localStorage.setItem(key, id), {
        key: visitorKey,
        id: treatmentVisitor,
      });
      const treatmentPage = await treatmentContext.newPage();
      await treatmentPage.goto("/products/mug");
      const panel = treatmentPage.getByRole("region", { name: "購入オプション" });
      await expect(panel).toBeVisible();
      await expect(panel.getByText("在庫あり（残り12点）")).toBeVisible();
      await expect(panel.getByText("通常2〜4日で発送・￥5,000以上で送料無料")).toBeVisible();
      await expect(treatmentPage.getByRole("heading", { name: "商品の仕様" })).toBeVisible();
      await expect(treatmentPage.getByText("￥5,000以上で送料無料（未満は￥550）")).toBeVisible();

      await treatmentPage.getByRole("combobox", { name: "数量" }).selectOption("3");
      await treatmentPage.getByRole("button", { name: "カートに入れる" }).click();
      await expect(treatmentPage.getByRole("status")).toContainText("3点をカートに入れました。");
      await expect(treatmentPage.getByRole("link", { name: "カート 3点" })).toBeVisible();

      // 再読み込みと別商品への遷移でも群1が維持され、在庫切れ商品の表示も確認する
      await treatmentPage.reload();
      await expect(treatmentPage.getByRole("region", { name: "購入オプション" })).toBeVisible();
      await treatmentPage.goto("/products/glass");
      const glassPanel = treatmentPage.getByRole("region", { name: "購入オプション" });
      await expect(glassPanel.getByText("在庫なし")).toBeVisible();
      await expect(treatmentPage.getByRole("button", { name: "カートに入れる" })).toBeDisabled();
      await treatmentContext.close();

      // D1 に各訪問者1件ずつ期待どおりの群が記録されていること
      const recorded = localDB(`SELECT user_id, actual_group FROM ab_test_assignments
        WHERE experiment_id = '${experimentId}'
          AND user_id IN ('${controlVisitor}', '${treatmentVisitor}')
        ORDER BY user_id`);
      expect(recorded).toEqual([
        { user_id: controlVisitor, actual_group: 0 },
        { user_id: treatmentVisitor, actual_group: 1 },
      ]);
    } finally {
      localDB(`DELETE FROM ab_test_assignments WHERE experiment_id = '${experimentId}';
        DELETE FROM ab_test_experiments WHERE experiment_id = '${experimentId}';`);
    }
  });

  test("割り付け API が失敗した場合は現行版（群0）にフォールバックし、購入操作できる", async ({ page }) => {
    await page.route("**/api/assignment", (route) => route.fulfill({ status: 500, body: "server error" }));

    await page.goto("/products/mug");
    await expect(page.getByText("在庫あり・通常2〜4日で発送")).toBeVisible();
    await expect(page.getByRole("region", { name: "購入オプション" })).toHaveCount(0);

    await page.getByRole("combobox", { name: "数量" }).selectOption("1");
    await page.getByRole("button", { name: "カートに入れる" }).click();
    await expect(page.getByRole("status")).toContainText("1点をカートに入れました。");
  });
});
