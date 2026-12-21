import assert from "node:assert/strict";
import { constants, copyFileSync, mkdirSync, mkdtempSync, readFileSync, readdirSync,
  realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve, sep } from "node:path";
import { withSimulator } from "./client.mjs";
import { deliver, localSample, prepare } from "./data.mjs";

function scenario(file) {
  const s = JSON.parse(readFileSync(file, "utf8"));
  function fields(obj, texts, others) {
    assert(obj && typeof obj === "object" && !Array.isArray(obj));
    for (const key of Object.keys(obj)) assert(texts.includes(key) || others.includes(key), key);
    for (const key of texts) {
      const v = obj[key];
      assert(typeof v === "string" && v.trim() === v && v.length && !/\p{Cc}/u.test(v), key);
    }
  }
  fields(s, ["role", "placement", "goal", "population", "metric"],
    ["id", "days", "a", "b", "cuped", "kpi", "retention", "limit", "non_inferiority_margin"]);
  assert(Number.isSafeInteger(s.id) && s.id > 0, "id");
  assert.match(s.placement, /^[a-z0-9-]+$/);
  assert([7, 14, 21].includes(s.days), "days");
  for (const rate of [s.a, s.b]) assert(Number.isInteger(rate) && rate > 0 && rate < 100, "a, b");
  if ("cuped" in s) assert.equal(typeof s.cuped, "boolean");
  const builtIn = ["購入率", "カート追加率", "売上（対象ユーザー1人あたり）", "継続率"];
  if ("kpi" in s) {
    fields(s.kpi, ["user_description", "name", "definition", "metric_type", "direction"], []);
    assert.equal(s.kpi.name, s.metric);
    assert(!builtIn.includes(s.metric));
    assert(["binary", "mean"].includes(s.kpi.metric_type), "metric_type");
    assert(["higher", "lower"].includes(s.kpi.direction), "direction");
  } else {
    assert(builtIn.includes(s.metric), "新しい指標には kpi が必要です。");
  }
  if (s.metric === "継続率") {
    assert(["再訪する", "再購入する"].includes(s.retention), "retention");
    assert(Number.isFinite(s.limit) && s.limit >= 0 && s.limit <= 100, "limit");
  } else {
    assert(!("retention" in s || "limit" in s), "継続率以外には retention と limit は使えません。");
  }
  const isBinary = s.metric !== "売上（対象ユーザー1人あたり）" && s.kpi?.metric_type !== "mean";
  if ("non_inferiority_margin" in s) {
    assert(typeof s.non_inferiority_margin === "number" && Number.isFinite(s.non_inferiority_margin) &&
      s.non_inferiority_margin > 0 && (!isBinary || s.non_inferiority_margin < 100),
      "non_inferiority_margin");
  }
  return s;
}

const [input, directory, port, output, a, b] = process.argv.slice(2);
const images = a && b ? { image_a: realpathSync(a), image_b: realpathSync(b) } : {};
assert(process.argv.length === 6 || (process.argv.length === 8 && a && b), "比較画像は2枚指定してください。");
const s = scenario(input);
const out = resolve(output);
mkdirSync(out, { recursive: true });
assert.equal(readdirSync(out).length, 0, "出力先は空のディレクトリを指定してください。");
const sample = await localSample(directory, port);
const root = realpathSync(mkdtempSync(join(tmpdir(), "abflow-simulation-")));
const day = 86400000;
const start = Math.floor(Date.now() / day) * day;
const cuts = [Math.ceil(s.days / 2), s.days].map(n => start + n * day);
const evidence = { synthetic: true, scenario: s, seed: s.id, forms: [], reports: [] };
const save = () => writeFileSync(join(out, "evidence.json"),
  JSON.stringify(evidence, null, 2).replaceAll(root, "<simulation>") + "\n");

async function run(call, clock) {
  const db = prepare(root, s, start - 2 * day);
  clock(start - day);
  if (s.kpi) {
    const kpi = await call("ab_kpi_add", s.kpi, [{ action: "この内容でKPIを保存する" }]);
    assert.equal(kpi.name, s.metric);
  }
  const nonInferiority = "non_inferiority_margin" in s;
  const answers = [
    nonInferiority ? { goal: s.goal, test_type: "悪化していないことを確認する（非劣性検定）" } : { goal: s.goal },
    { metric: s.metric },
  ];
  if (s.retention) answers.push({ event: s.retention, max_sales_decline_percent: s.limit });
  if (nonInferiority) answers.push({ non_inferiority_margin: s.non_inferiority_margin });
  answers.push({ duration: "詳細設定を変更する" }, { population: s.population },
    { duration: s.days + "日" }, { action: "この内容で登録する" });
  const { plan, status } = await call("ab_register", { database: db.file }, answers);
  assert.equal(status, "REGISTERED");
  assert.match(plan.id, /^ab-[a-f0-9]{32}$/);
  assert.match(plan.salt, /^[a-f0-9]{32}$/);
  assert(plan.seed_finder, "登録時の割り付け候補の選定結果がありません。");
  assert.equal(plan.groups, 2);
  assert.equal(plan.sequential.method, "weighted_bonferroni");
  assert.equal(Date.parse(plan.start), start);
  assert.equal(plan.look1_days, Math.ceil(s.days / 2));
  assert.equal(plan.look2_days, s.days);
  assert.equal(plan.population, s.population);
  assert.equal(!!plan.use_cuped, s.cuped ?? false);
  if (nonInferiority) {
    const expectedMargin = plan.metric_type === "binary" ? s.non_inferiority_margin / 100 : s.non_inferiority_margin;
    assert(Number.isFinite(plan.non_inferiority_margin) &&
      Math.abs(plan.non_inferiority_margin - expectedMargin) <= 1e-12 * expectedMargin,
      "non_inferiority_margin");
  } else {
    assert.equal(plan.non_inferiority_margin, undefined);
  }
  evidence.plan = plan;
  evidence.status = status;
  save();

  const id = { id: plan.id };
  async function next(stage) {
    const result = await call("ab_next", id, [{ confirm: true }]);
    assert.equal(result.stage, stage);
    evidence.reports.push(result);
    const saved = await call("ab_status", id);
    assert.deepEqual(saved.reports, evidence.reports);
    evidence.status = saved.status;
    save();
    if (stage === "aa") {
      assert(["AA_PASSED", "AA_FAILED"].includes(result.outcome));
      assert.equal(result.comparisons?.length ?? 0, 0, "候補選定に使った過去データで効果検定を行っています。");
    } else if (result.outcome !== "STOPPED") {
      db.verifyDaily(result);
      if (nonInferiority) assert.equal(result.best_group, undefined, "非劣性検定では best_group を設定しません。");
    }
    return result.outcome;
  }
  const aa = await next("aa");
  if (aa === "AA_PASSED") {
    const aaSQL = await call("ab_sql", { ...id, table: "prior", stage: "aa" });
    const abSQL = await call("ab_sql", { ...id, table: "exposed", stage: "ab" });
    const rows = await deliver(sample, plan, s.placement, cuts);
    evidence.assignment = db.observe(rows, aaSQL, abSQL, cuts);
    save();
    clock(cuts[0]);
    if (await next("look1") === "CONTINUE") {
      clock(cuts[1]);
      await next("look2");
    }
  }
  assert(["AA_FAILED", "STOPPED", "COMPLETE"].includes(evidence.status));
  const report = await call("ab_report", { ...id, synthetic: true, ...images });
  assert.equal(report.synthetic, true);
  assert.equal(report.status, evidence.status);
  const html = realpathSync(report.path);
  assert(html.startsWith(root + sep) && html.endsWith(".html"));
  assert.equal(readFileSync(html, "utf8").match(/<img /g)?.length ?? 0, a ? 2 : 0);
  copyFileSync(html, join(out, "report.html"), constants.COPYFILE_EXCL);
  evidence.report = "report.html";
  save();
  console.log(JSON.stringify({ ...id, status: evidence.status, stage: evidence.reports.at(-1).stage, out }));
}

try {
  await withSimulator(root, evidence, run);
} catch (error) {
  evidence.error = error.message;
  save();
  throw error;
} finally {
  rmSync(root, { recursive: true, force: true });
}
