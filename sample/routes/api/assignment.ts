import * as v from "valibot";
import { and, db, eq, gt, isNull, lte, or } from "void/db";
import { defineHandler } from "void/handler";
import { abTestAssignments, abTestExperiments } from "../../db/schema";

const assignmentInput = v.object({
  placement: v.optional(v.pipe(v.string(), v.regex(/\P{White_Space}/u, "placement must be a non-blank string")), "home-cta"),
  user_id: v.pipe(v.string(), v.regex(/\P{White_Space}/u, "user_id must be a non-blank string")),
});
const buckets = 10_000n;

export const POST = defineHandler.withValidator({ body: assignmentInput })(async (c, { body }) => {
  const { user_id: userId } = body;
  const now = Date.now();
  const experiment = await db.select().from(abTestExperiments).where(and(
    eq(abTestExperiments.placement, body.placement),
    eq(abTestExperiments.active, true),
    eq(abTestExperiments.groupCount, 2),
    lte(abTestExperiments.startsAt, now),
    or(isNull(abTestExperiments.endsAt), gt(abTestExperiments.endsAt, now)),
  )).get();
  if (!experiment) return c.json({ error: "no active experiment" }, 404);

  // Like Statsig, hash the experiment salt with the user ID into 10,000 buckets.
  // Use abflow's exact input format and first 60 bits to match GroupSQL.
  const hash = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(`${experiment.salt}:${userId}`));
  const bucket = (new DataView(hash).getBigUint64(0) >> 4n) % buckets;
  const actualGroup = Number(bucket * BigInt(experiment.groupCount) / buckets);

  const { experimentId } = experiment;
  const [inserted] = await db.insert(abTestAssignments)
    .values({ experimentId, userId, actualGroup, assignedAt: now })
    .onConflictDoNothing()
    .returning({ group: abTestAssignments.actualGroup });
  const assignment = inserted ?? await db.select({ group: abTestAssignments.actualGroup })
    .from(abTestAssignments).where(and(
      eq(abTestAssignments.experimentId, experimentId),
      eq(abTestAssignments.userId, userId),
    )).get();
  if (!assignment) return c.json({ error: "assignment unavailable" }, 503);
  return { experiment_id: experimentId, group: assignment.group };
});
