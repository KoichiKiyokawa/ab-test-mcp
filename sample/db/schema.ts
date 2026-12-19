import { sql } from "void/db";
import { check, integer, primaryKey, sqliteTable, text, uniqueIndex } from "void/schema-d1";

export const abTestExperiments = sqliteTable("ab_test_experiments", {
  experimentId: text("experiment_id").primaryKey().notNull(),
  placement: text("placement").notNull(),
  salt: text("salt").notNull(),
  groupCount: integer("group_count").notNull(),
  active: integer("active", { mode: "boolean" }).notNull().default(false),
  startsAt: integer("starts_at").notNull(),
  endsAt: integer("ends_at"),
}, (table) => [
  uniqueIndex("ab_test_experiments_active_placement").on(table.placement).where(sql`${table.active} = 1`),
  check("ab_test_experiments_salt_hex", sql`length(${table.salt}) = 32 AND ${table.salt} NOT GLOB '*[^0-9a-fA-F]*'`),
  check("ab_test_experiments_group_count", sql`${table.groupCount} BETWEEN 2 AND 10000`),
  check("ab_test_experiments_dates", sql`${table.endsAt} IS NULL OR ${table.endsAt} > ${table.startsAt}`),
]);

export const abTestAssignments = sqliteTable("ab_test_assignments", {
  experimentId: text("experiment_id").notNull().references(() => abTestExperiments.experimentId),
  userId: text("user_id").notNull(),
  actualGroup: integer("actual_group").notNull(),
  assignedAt: integer("assigned_at").notNull(),
}, (table) => [
  primaryKey({ columns: [table.experimentId, table.userId] }),
]);
