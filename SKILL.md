---
name: abflow
description: Plan and analyze A/B experiments using the abflow MCP server. The server, not the model, owns experiment state, user confirmation, assignment, and statistics.
---

When the user requests A/B experiment design or analysis, call abflow's MCP tools.

- New experiment: call `ab_register`. Pass `goal`, `metric`, `database`, and `non_inferiority` only when the user already provided those values. The server asks for missing information, estimates detectable effects, and elicits approval of the final plan. Do not answer the form for the user.
- Team KPI: when asked 「KPIを足す」 without details, ask one short question in chat about what to measure. Once the user describes it, derive a short name and per-user definition from the conversation. Ask one plain-language question in chat if the meaning, value representation, or desired direction remains unclear. Pass the user's description and normalized draft to `ab_kpi_add` for a single confirmation. If the tool returns a question, ask it in chat. Let the user answer the confirmation. Later registration forms list the saved KPI.
- Sample experiment: call `ab_register` with `sample: true` when the user asks to try synthetic data. The server prepares the database after confirmation. Use `ab_next` to run the sample's stages when allowed.
- Existing experiment: `ab_status` with its ID; `ab_next` with its ID runs only the next permissible step. Do not substitute a different test, run ad-hoc significance checks, create another ID to retry a failed A/A, or bypass time gates.
- When `plan.seed_finder` is present the server selects one of 200 assignment salts before the experiment. The historical check reuses the selection data. Describe it as a diagnostic, never an independent test. Do not search for another salt or change existing plans.
- Assignment: `ab_sql` with experiment ID, prepared table name and `aa` or `ab`.
- Prepare DuckDB tables using the documented schema and the user's agreed metric and population definitions. Include all assigned users, including users with zero outcomes. Actual A/B group must come from exposure logs, not reconstructed assignments.
- For plans with `daily_values_required`, include one daily value per elapsed 24-hour window, with NULL only before assignment and 0 for no event afterwards. Keep the first look’s daily history unchanged. Summarize the daily B minus A contrasts and concentration from `daily_analysis`, using the reported sensitivity to omitting a day when available. These are descriptive, unadjusted comparisons. Do not test each day or change the decision. Never infer missing days from cumulative snapshots.
- If elicitation is not supported, report the error; do not fabricate approval.
- Use the server's numerical values and decisions. New experiments use weighted Bonferroni for two looks, with a stricter interim threshold. Follow the stored plan for existing experiments.
- At `look1`, proceed to `look2` only after `CONTINUE`. If the report says `COMPLETE`, testing has ended, including at the interim look. Use `ab_status` to review results. Never request an extra look.
- Report a winner only when a completed report contains `best_group` (group 0 is the control). For non-inferiority plans (`plan.non_inferiority_margin > 0`), report non-inferiority only for groups listed in `non_inferior_to_control` and do not claim superiority. When `sales_guardrail_pending_review` is present, give the primary metric results and tell the user to verify sales before deciding whether to adopt the change.
- When testing is complete or the user asks for a report, call `ab_report` with the experiment ID and link the local HTML file in `path`. Use `synthetic: true` for simulated data. The built-in sample is marked automatically. For a two-group report, include both `image_a` and `image_b` when the user supplies or authorizes screenshots. Use absolute paths to local PNG or JPEG images of the same screen state and check for private information. Omit both if unavailable. The report uses the saved state and includes the goal, population and metric text. Check that text before sharing and do not send the file to others without permission.

The server handles enforcement within its own process. Do not directly edit the state files.
