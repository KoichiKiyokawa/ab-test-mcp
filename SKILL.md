---
name: abflow
description: Plan and analyze A/B experiments using the abflow MCP server. The server, not the model, owns experiment state, user confirmation, assignment, and statistics.
---

When the user requests A/B experiment design or analysis, call abflow's MCP tools.

- New experiment: `ab_register` without arguments. The server elicits parameters and then elicits approval of a duration after computing MDE. Do not answer the form for the user.
- Existing experiment: `ab_status` with its ID; `ab_next` with its ID runs only the next permissible step. Do not substitute a different test, run ad-hoc significance checks, create another ID to retry a failed A/A, or bypass time gates.
- Assignment: `ab_sql` with experiment ID, prepared table name and `aa` or `ab`.
- Prepare DuckDB tables using the documented schema and the user's agreed metric and population definitions. Include all assigned users, including users with zero outcomes. Actual A/B group must come from exposure logs, not reconstructed assignments.
- If elicitation is not supported, report the error; do not fabricate approval.
- Use the server's report verbatim for numerical values and decisions. Do not declare a winner at look1 or when no unique winner is established.

The server handles enforcement within its own process. Do not directly edit the state files.
