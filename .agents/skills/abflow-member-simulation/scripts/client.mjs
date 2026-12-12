import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { copyFileSync, cpSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { createInterface } from "node:readline";

export async function withSimulator(root, evidence, run) {
  copyFileSync("go.mod", join(root, "go.mod"));
  cpSync("internal", join(root, "internal"), {
    recursive: true, filter: path => !path.endsWith("_test.go")
  });
  copyFileSync(new URL("./simulator_test.go", import.meta.url), join(root, "internal/mcp/simulator_test.go"));
  const binary = join(root, "mcp.test");
  execFileSync("go", ["test", "-c", "-o", binary, "./internal/mcp"], {
    cwd: root, stdio: "inherit",
    env: { ...process.env, GOTOOLCHAIN: "local", GOWORK: "off", GOPROXY: "off" }
  });
  const server = spawn(binary, ["-test.run=^TestMemberSimulation$", "-test.timeout=10m"], {
    cwd: root, stdio: ["pipe", "pipe", "inherit"],
    env: { PATH: process.env.PATH, TZ: "Asia/Tokyo", ABFLOW_SIMULATION_SEED: String(evidence.seed) }
  });
  const exit = once(server, "exit");
  const lines = createInterface({ input: server.stdout })[Symbol.asyncIterator]();
  const send = data => server.stdin.write(JSON.stringify({ jsonrpc: "2.0", ...data }) + "\n");
  const clock = time => writeFileSync(join(root, "clock"), new Date(time).toISOString());
  async function receive() {
    const line = await lines.next();
    assert(!line.done, "シミュレーション用サーバーが停止しました。");
    const message = JSON.parse(line.value);
    assert(!message.error, JSON.stringify(message.error));
    return message;
  }

  let id = 1;
  async function call(name, args, answers = []) {
    send({ id: ++id, method: "tools/call", params: { name, arguments: args } });
    let reply = await receive();
    while (reply.method === "elicitation/create") {
      const { message, requestedSchema: schema } = reply.params;
      const content = answers.shift();
      assert(content, message);
      for (const key of schema.required) assert(Object.hasOwn(content, key), message);
      for (const [key, value] of Object.entries(content)) {
        const field = schema.properties[key];
        assert(field && (!field.enum || field.enum.includes(value)), message);
      }
      evidence.forms.push({ name, message, content });
      send({ id: reply.id, result: { action: "accept", content } });
      reply = await receive();
    }
    assert.equal(reply.id, id);
    const text = reply.result.content[0].text;
    assert(!reply.result.isError, text);
    assert.equal(answers.length, 0, name);
    return JSON.parse(text);
  }

  try {
    send({ id, method: "initialize", params: {
      protocolVersion: "2025-11-25", capabilities: { elicitation: { form: {} } },
      clientInfo: { name: "member-simulation", version: "1" }
    } });
    assert.equal((await receive()).id, id);
    send({ method: "notifications/initialized" });
    send({ id: ++id, method: "tools/list" });
    assert((await receive()).result.tools.some(tool => tool.name === "ab_report"),
      "ab_report を含む版のリポジトリで実行してください。");
    await run(call, clock);
  } finally {
    server.stdin.end();
    assert.equal((await exit)[0], 0);
  }
}
