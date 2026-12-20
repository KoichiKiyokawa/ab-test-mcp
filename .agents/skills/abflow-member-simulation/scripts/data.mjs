import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { existsSync, globSync, readFileSync, realpathSync, statSync, unlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, join, sep } from "node:path";
import { DatabaseSync } from "node:sqlite";

const users = 600;
const day = 86400000;
const emptyD1 = `NOT EXISTS (SELECT 1 FROM ab_test_experiments)
  AND NOT EXISTS (SELECT 1 FROM ab_test_assignments)`;

// Prove that this port serves the disposable copy before writing any experiment.
export async function localSample(directory, port) {
  assert(/^[1-9]\d{0,4}$/.test(port) && Number(port) <= 65535, "PORT が不正です。");
  const sample = realpathSync(directory);
  assert([tmpdir(), "/tmp"].some(dir => sample.startsWith(realpathSync(dir) + sep)),
    "一時ディレクトリに用意した sample のコピーを指定してください。");
  assert.notEqual(sample, realpathSync("sample"), "元の sample は使用できません。");
  assert.equal(JSON.parse(readFileSync(join(sample, "package.json"))).name, "abflow-ec-sample");
  const local = part => {
    const path = join(sample, part);
    assert.equal(realpathSync(path), path, "リンク先のデータは使用できません。");
    return path;
  };
  assert(!existsSync(join(sample, ".void/local-d1.json")), "D1 の保存先を変更しないでください。");
  // Miniflare also stores alarm metadata alongside the D1 database.
  const files = globSync(".void/v*/d1/*/*.sqlite", { cwd: sample })
    .filter(path => basename(path) !== "metadata.sqlite");
  assert.equal(files.length, 1, "専用のローカル D1 を1つ用意してください。");
  const file = local(files[0]);
  assert.equal(statSync(file).nlink, 1);
  const db = new DatabaseSync(file, { readOnly: true });
  try {
    assert(db.prepare(`SELECT 1 WHERE ${emptyD1}`).get(), "実験と割り付けが空の D1 を用意してください。");
  } finally {
    db.close();
  }
  const url = "http://127.0.0.1:" + port;
  const request = (path, options) => fetch(url + path, {
    ...options, redirect: "error", signal: AbortSignal.timeout(15000)
  });
  const name = "abflow-" + randomUUID() + ".txt";
  const token = randomUUID();
  const probe = join(local("public"), name);
  writeFileSync(probe, token, { flag: "wx" });
  try {
    // Vite indexes new public files asynchronously.
    for (let attempt = 0; attempt < 20; attempt++) {
      const response = await request("/" + name);
      const body = await response.text();
      if (response.ok && body === token) return { file, request };
      await new Promise(resolve => setTimeout(resolve, 100));
    }
    assert.fail("配信元が SAMPLE_DIR と一致しません。");
  } finally {
    unlinkSync(probe);
  }
}

export async function deliver({ file, request }, plan, placement, cuts) {
  const db = new DatabaseSync(file);
  try {
    const start = Date.parse(plan.start);
    assert(start <= Date.now() && Date.now() < start + day);
    const inserted = db.prepare(`INSERT INTO ab_test_experiments
      (experiment_id, placement, salt, group_count, active, starts_at, ends_at)
      SELECT ?, ?, ?, 2, 1, ?, ? WHERE ${emptyD1}`)
      .run(plan.id, placement, plan.salt, start, cuts[1]);
    assert.equal(inserted.changes, 1, "実験と割り付けが空の D1 を用意してください。");

    const responses = new Map();
    async function assign(i) {
      const user_id = "visitor-" + i;
      const response = await request("/api/assignment", {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ user_id, placement })
      });
      assert.equal(response.status, 200, user_id);
      const row = await response.json();
      assert.equal(row.experiment_id, plan.id);
      assert([0, 1].includes(row.group));
      if (responses.has(user_id)) assert.equal(row.group, responses.get(user_id));
      responses.set(user_id, row.group);
    }
    const log = db.prepare(`SELECT user_id, actual_group, assigned_at FROM ab_test_assignments
      WHERE experiment_id = ? ORDER BY user_id`);
    await assign(0);
    assert.equal(log.get(plan.id)?.actual_group, responses.get("visitor-0"));
    let next = 1;
    await Promise.all(Array.from({ length: 6 }, async () => {
      while (next < users) await assign(next++);
    }));
    await assign(0);
    const rows = log.all(plan.id);
    assert.equal(rows.length, users);
    for (const { user_id, actual_group, assigned_at } of rows) {
      assert.equal(responses.get(user_id), actual_group);
      assert(Number.isSafeInteger(assigned_at) && start <= assigned_at && assigned_at < start + day);
      responses.delete(user_id);
    }
    assert.equal(responses.size, 0);
    return rows;
  } finally {
    db.close();
  }
}

export function prepare(root, s, historyEnd) {
  const file = join(root, "synthetic.duckdb");
  function duck(sql) {
    const result = execFileSync("duckdb",
      ["-batch", "-bail", "-init", "/dev/null", "-json", file, "-c", sql],
      { cwd: root, encoding: "utf8" }).trim();
    return result && JSON.parse(result);
  }
  const mean = s.metric === "売上（対象ユーザー1人あたり）" || s.kpi?.metric_type === "mean";
  const aggregate = mean ? "list_sum" : "list_max";
  const value = mean ? "1320 + (i%4)*660 + pre_metric/2" : "1";
  const pre = mean ? "(i%5)*1100" : "(i%5=0)::INTEGER";
  // Equal daily chances, calibrated to the probability of at least one event over s.days.
  const series = (phase, days, rate) => `list_transform(range(1, ${days}+1), lambda k:
    IF(hash('${phase}', ${s.id}, i, k) % 1000000 < 1e6 * (1-pow(1-(${rate})/100, 1.0/${s.days})),
      ${value}, 0)::DOUBLE)`;
  duck(`CREATE TABLE historical AS WITH x AS (
      SELECT d, i, ${pre} AS pre_metric
      FROM (VALUES (7), (14), (21)) AS days(d) CROSS JOIN range(${users}) AS visitors(i))
    SELECT d::INTEGER AS duration_days, make_timestamptz(${historyEnd} * 1000) AS cutoff_at,
      'visitor-'||i AS user_id, ${aggregate}(${series("historical", "d", s.a)})::DOUBLE AS metric
      ${s.cuped ? ", pre_metric::DOUBLE AS pre_metric" : ""}
    FROM x;
    CREATE TABLE observed (duration_days INTEGER, cutoff_at TIMESTAMPTZ,
      user_id VARCHAR, metric DOUBLE, pre_metric DOUBLE, actual_group INTEGER,
      daily_values DOUBLE[] NOT NULL,
      PRIMARY KEY(duration_days,cutoff_at,user_id));`);

  function assignmentSQL(statement) {
    const sql = statement.trim().replace(/;$/, "");
    assert(/^SELECT\s/i.test(sql) && !sql.includes(";"));
    return sql;
  }

  const interim = Math.ceil(s.days / 2);
  function observe(rows, aaSQL, abSQL, cuts) {
    writeFileSync(join(root, "assignments.json"), JSON.stringify(rows));
    const [match] = duck(`CREATE TABLE exposed AS SELECT * FROM read_json_auto('assignments.json');
      CREATE VIEW prior AS SELECT user_id FROM historical WHERE duration_days = ${s.days};
      WITH aa AS (${assignmentSQL(aaSQL)}), ab AS (${assignmentSQL(abSQL)})
      SELECT count(*) AS n, count(DISTINCT user_id) AS ids,
        count(*) FILTER (WHERE aa.expected_group IS DISTINCT FROM actual_group) AS aa_mismatches,
        count(*) FILTER (WHERE ab.expected_group IS DISTINCT FROM actual_group) AS mismatches
      FROM exposed FULL JOIN aa USING(user_id) FULL JOIN ab USING(user_id);`);
    assert.deepEqual(match, { n: users, ids: users, aa_mismatches: 0, mismatches: 0 });
    const [result] = duck(`INSERT INTO observed
      WITH x AS (SELECT user_id, actual_group,
        split_part(user_id, '-', -1)::BIGINT AS i, ${pre} AS pre_metric FROM exposed),
      full_period AS (
        SELECT *, ${series("observed", s.days, `IF(actual_group=0, ${s.a}, ${s.b})`)} AS all_days FROM x),
      snapshots AS (
        SELECT *, all_days[:days] AS daily_values
        FROM full_period CROSS JOIN (VALUES
          (${interim}, make_timestamptz(${cuts[0]} * 1000)),
          (${s.days}, make_timestamptz(${cuts[1]} * 1000))
        ) AS schedule(days, cutoff_at))
      SELECT days, cutoff_at, user_id, ${aggregate}(daily_values), pre_metric, actual_group, daily_values
      FROM snapshots;
      SELECT count(*) AS observations, count(*) FILTER (WHERE metric=0) AS zero_rows FROM observed;`);
    assert.equal(result.observations, 2 * users);
    assert(result.zero_rows > 0);
    const [{ consistent }] = duck(`SELECT count(*) AS consistent FROM observed a JOIN observed b
      USING(user_id, actual_group) WHERE a.duration_days=${interim} AND b.duration_days=${s.days}
      AND len(b.daily_values)=${s.days} AND a.daily_values=b.daily_values[:${interim}];`);
    assert.equal(consistent, users);
    return { users, aa_mismatches: match.aa_mismatches, mismatches: match.mismatches, ...result };
  }

  function verifyDaily(report) {
    const days = report.stage === "look1" ? interim : s.days;
    assert(Array.isArray(report.daily) && report.daily.length === days, "判定時点までの日別集計が必要です。");
    const rows = duck(`SELECT actual_group, metric, daily_values FROM observed WHERE duration_days=${days}`);
    const total = values => mean ? values.reduce((a, b) => a + b, 0) : Number(values.includes(1));
    for (const { metric, daily_values } of rows) {
      assert.equal(daily_values.length, days);
      assert(daily_values.every(v => mean ? Number.isFinite(v) : v === 0 || v === 1));
      assert.equal(metric, total(daily_values));
    }
    for (const g of [0, 1]) {
      const group = rows.filter(r => r.actual_group === g);
      function checkMean(actual, value) {
        const expected = group.reduce((sum, r) => sum + value(r), 0) / group.length;
        assert(Number.isFinite(actual) && Math.abs(actual - expected) < 1e-9,
          `群${g} の平均が一致しません。期待値 ${expected}、実測値 ${actual}`);
      }
      assert.equal(report.counts[g], group.length);
      checkMean(report.means[g], r => r.metric);
      for (const [i, entry] of report.daily.entries()) {
        assert.equal(entry.day, i + 1);
        assert.equal(entry.counts[g], group.length);
        checkMean(entry.means[g], r => r.daily_values[i]);
        checkMean(entry.means_without_day[g], r => total(r.daily_values.toSpliced(i, 1)));
      }
    }
  }
  return { file, observe, verifyDaily };
}
