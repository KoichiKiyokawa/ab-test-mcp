import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";

function localDB(sql: string) {
  const output = execFileSync("pnpm", ["exec", "void", "db", "execute", "--json", sql], { encoding: "utf8" });
  return JSON.parse(output)[0].results;
}

test("配置先を省略した場合だけトップページの実験を使う", async ({ request }) => {
  const user_id = randomUUID();
  const home = await request.post("/api/assignment", { data: { user_id } });
  expect(home.ok()).toBe(true);
  const explicit = await request.post("/api/assignment", { data: { user_id, placement: "home-cta" } });
  expect(await explicit.json()).toEqual(await home.json());

  const missing = await request.post("/api/assignment", { data: { user_id, placement: randomUUID() } });
  expect(missing.status()).toBe(404);
});

test("無効な配置先でトップページに割り付けない", async ({ request }) => {
  for (const placement of ["", "　 ", null, 42, false]) {
    const response = await request.post("/api/assignment", { data: { user_id: randomUUID(), placement } });
    expect(response.status()).toBe(400);
  }
});

test("同じ訪問者を指定した配置先の配信期間内の実験にだけ割り付ける", async ({ request }) => {
  const user_id = randomUUID();
  const id = randomUUID();
  const placement = `test-${id}`;
  const assign = () => request.post("/api/assignment", { data: { user_id, placement } });
  localDB(`INSERT INTO ab_test_experiments (experiment_id, placement, salt, group_count, active, starts_at)
    VALUES ('${id}', '${placement}', lower(hex(randomblob(16))), 2, 1, 0)`);
  try {
    const first = await (await assign()).json();
    expect(first.experiment_id).toBe(id);
    expect([0, 1]).toContain(first.group);
    expect(await (await assign()).json()).toEqual(first);

    localDB(`UPDATE ab_test_experiments SET ends_at = 1 WHERE experiment_id = '${id}'`);
    expect((await assign()).status()).toBe(404);
    expect(localDB(`SELECT experiment_id, actual_group FROM ab_test_assignments WHERE user_id = '${user_id}'`))
      .toEqual([{ experiment_id: id, actual_group: first.group }]);
  } finally {
    localDB(`DELETE FROM ab_test_assignments WHERE experiment_id = '${id}';
      DELETE FROM ab_test_experiments WHERE experiment_id = '${id}';`);
  }
});
