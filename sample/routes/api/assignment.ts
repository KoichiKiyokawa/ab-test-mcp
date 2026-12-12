import { createHash } from "node:crypto";
import * as v from "valibot";
import { defineHandler } from "void/handler";

const assignmentInput = v.object({ user_id: v.pipe(v.string(), v.regex(/\P{White_Space}/u)) });
const buckets = 10_000n;

const experimentID = process.env.ABFLOW_EXPERIMENT_ID ?? "home-cta";
const salt = process.env.ABFLOW_EXPERIMENT_SALT ?? "a0b1c2d3e4f506172839405162738495";
if (!/^[0-9a-f]{32}$/i.test(salt)) {
  throw new Error("ABFLOW_EXPERIMENT_SALT must be a 32-character hex string");
}

export const POST = defineHandler(async (c) => {
  c.header("Cache-Control", "no-store");
  const input = v.safeParse(assignmentInput, await c.req.json().catch(() => undefined));
  if (!input.success) return c.json({ error: "user_id must be a non-blank string" }, 400);

  // Like Statsig, hash the experiment salt with the user ID into 10,000 buckets.
  // Use abflow's exact input format and first 60 bits to match GroupSQL.
  const hash = createHash("sha256").update(`${salt}:${input.output.user_id}`).digest("hex");
  const bucket = BigInt(`0x${hash.slice(0, 15)}`) % buckets;
  const group = Number(bucket * 2n / buckets);
  return c.json({ experiment_id: experimentID, group });
});
