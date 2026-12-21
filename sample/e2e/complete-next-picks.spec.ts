import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { expect, type Page, test } from "@playwright/test";

test.use({ viewport: { width: 1280, height: 900 } });

const placement = "complete-next-picks";

function localDB(sql: string) {
  const output = execFileSync("pnpm", ["exec", "void", "db", "execute", "--json", sql], { encoding: "utf8" });
  return JSON.parse(output)[0].results;
}

async function completeDemoMemberOrder(page: Page) {
  await page.goto("/login");
  await page.getByRole("button", { name: "デモ会員でログイン" }).click();
  await expect(page.getByRole("heading", { name: "注文履歴", exact: true })).toBeVisible();
  await page.goto("/products/mug");
  await page.getByRole("button", { name: "カートに入れる" }).click();
  await page.getByRole("link", { name: "カートを見る" }).click();
  await page.getByRole("link", { name: "購入手続きへ" }).click();
  await page.getByRole("button", { name: "注文を確定する" }).click();
  await expect(page.getByRole("heading", { name: "ご注文を受け付けました" })).toBeVisible();
}

test("群0では現行版の注文完了画面を表示し、群1では次のおすすめとカテゴリ導線から遷移できる", async ({ page }) => {
  let assignedGroup: 0 | 1 = 0;
  await page.route("**/api/assignment", async (route) => {
    const body = route.request().postDataJSON();
    if (body?.placement === placement) {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ experiment_id: "complete-next-picks-e2e", group: assignedGroup }),
      });
      return;
    }
    await route.continue();
  });

  await completeDemoMemberOrder(page);
  const completeUrl = page.url();
  await expect(page.getByRole("heading", { name: "次のお買い物に" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "買い物を続ける" })).toBeVisible();
  await expect(page.getByRole("link", { name: "注文履歴を見る" })).toBeVisible();

  assignedGroup = 1;
  await page.reload();
  const section = page.getByRole("region", { name: "次のお買い物に" });
  await expect(section).toBeVisible();
  await expect(section.getByRole("link", { name: /白釉のマグカップ/ })).toHaveCount(0);
  await expect(section.getByRole("link", { name: /琥珀色のリブグラス/ })).toHaveCount(0);
  await expect(section.getByRole("link", { name: /オークの木製トレー/ })).toBeVisible();
  await expect(section.getByRole("link", { name: /コットンのフェイスタオル/ })).toBeVisible();
  await expect(section.getByRole("link", { name: /布張りのA5ノート/ })).toBeVisible();

  await section.getByRole("link", { name: /オークの木製トレー/ }).click();
  await expect(page.getByRole("heading", { name: "オークの木製トレー" })).toBeVisible();

  await page.goto(completeUrl);
  await page.getByRole("region", { name: "次のお買い物に" }).getByRole("link", { name: /収納・生活雑貨.*使う場所に/ }).click();
  await expect(page.getByRole("heading", { name: "収納・生活雑貨" })).toBeVisible();
  await expect(page).toHaveURL(/\/products\?category=storage$/);
});

test("同じ訪問者には注文完了画面で一貫した群を割り付けて表示する", async ({ page }) => {
  const id = randomUUID();
  const visitorId = `visitor-${randomUUID()}`;
  localDB(`INSERT INTO ab_test_experiments (experiment_id, placement, salt, group_count, active, starts_at)
    VALUES ('${id}', '${placement}', lower(hex(randomblob(16))), 2, 1, 0)`);
  try {
    await page.addInitScript((vid) => {
      localStorage.setItem("abflow-ec-visitor-id", vid);
    }, visitorId);

    const firstResponsePromise = page.waitForResponse(
      (res) => res.url().includes("/api/assignment") && res.request().postDataJSON()?.placement === placement,
    );
    await completeDemoMemberOrder(page);
    const firstResponse = await firstResponsePromise;
    expect(firstResponse.status()).toBe(200);
    const firstPayload = await firstResponse.json();
    expect(firstPayload.experiment_id).toBe(id);
    expect([0, 1]).toContain(firstPayload.group);

    const nextHeading = page.getByRole("heading", { name: "次のお買い物に" });
    await expect(nextHeading).toHaveCount(firstPayload.group === 1 ? 1 : 0);

    const secondResponsePromise = page.waitForResponse(
      (res) => res.url().includes("/api/assignment") && res.request().postDataJSON()?.placement === placement,
    );
    await page.reload();
    const secondPayload = await (await secondResponsePromise).json();
    expect(secondPayload).toEqual(firstPayload);
    await expect(nextHeading).toHaveCount(firstPayload.group === 1 ? 1 : 0);

    expect(localDB(`SELECT experiment_id, actual_group FROM ab_test_assignments WHERE experiment_id = '${id}' AND user_id = '${visitorId}'`))
      .toEqual([{ experiment_id: id, actual_group: firstPayload.group }]);
  } finally {
    localDB(`DELETE FROM ab_test_assignments WHERE experiment_id = '${id}';
      DELETE FROM ab_test_experiments WHERE experiment_id = '${id}';`);
  }
});

test("割り付けAPIが失敗したときは現行版の注文完了画面にフォールバックする", async ({ page }) => {
  await page.route("**/api/assignment", async (route) => {
    const body = route.request().postDataJSON();
    if (body?.placement === placement) {
      await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "unavailable" }) });
      return;
    }
    await route.continue();
  });

  await completeDemoMemberOrder(page);
  await expect(page.getByRole("heading", { name: "ご注文を受け付けました" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "次のお買い物に" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "買い物を続ける" })).toBeVisible();
});
