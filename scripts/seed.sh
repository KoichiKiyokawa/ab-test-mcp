#!/usr/bin/env bash
set -euo pipefail

# Realistic large-scale A/B testing seed generator for abflow (DuckDB).
# Requires only `duckdb` in PATH.

usage() {
  cat <<'EOF'
Usage:
  scripts/seed.sh [init] [options]
      Generate realistic large-scale `historical` & `historical_cvr` tables
      (plus empty `observed` & `observed_cvr` tables) in a DuckDB database.

  scripts/seed.sh observed [options]
      Populate cumulative look1 & look2 rows with daily values in an `observed` table
      matching abflow's exact SHA-256 assignment formula.

Options for `init` (default command):
  -o, --out PATH              Output DuckDB file (default: demo.duckdb)
  -n, --users N               Unique users over 21 days (default: 200000)
      --historical-end ISO    cutoff_at TIMESTAMPTZ for historical
                              (default: today 00:00:00Z UTC)
      --seed FLOAT            DuckDB RNG seed in [0, 1] (default: 0.42)
      --force                 Overwrite existing DuckDB file if present
  -h, --help                  Show this help

Options for `observed`:
      --state FILE            abflow state JSON file (auto-fills db, table,
                              salt, start, days, groups, metric_type)
  -o, --out PATH              Target DuckDB file (overrides --state)
      --table NAME            Target observed table (default: observed)
      --salt HEX32            32-char hex salt from ab_register
      --start ISO             Experiment start TIMESTAMPTZ (e.g. 2026-12-15T00:00:00Z)
      --days 7|14|21          Total experiment duration in days (default: 14)
      --groups N              Number of experiment groups (default: 2)
      --metric-type TYPE      mean or binary (default: mean)
  -n, --users N               Unique users over look2_days (default: 200000)
      --effects CSV           Relative lift per group, comma-separated
                              (e.g. "0,0.03" for +3% on group 1; default: 0,0.03...)
      --srm-drop RATE         Optional drop rate for group 1 to simulate SRM
                              (e.g. 0.05 drops 5% of group 1; default: 0)
      --seed FLOAT            DuckDB RNG seed in [0, 1] (default: 0.73)
  -h, --help                  Show this help

Examples:
  # 1. Create a 200k-user realistic DuckDB (ARPU + CVR tables)
  ./scripts/seed.sh --out demo.duckdb --users 200000 --force

  # 2. Scale up to 1M users
  ./scripts/seed.sh --out big.duckdb --users 1000000 --force

  # 3. After `ab_register`, populate look1 & look2 observed data from state JSON
  ./scripts/seed.sh observed --state "$HOME/Library/Application Support/abflow/my_exp.json" --effects "0,0.03"

  # 4. Simulate SRM (Sample Ratio Mismatch) on group 1
  ./scripts/seed.sh observed --state "$HOME/Library/Application Support/abflow/my_exp.json" --effects "0,0.03" --srm-drop 0.05
EOF
}

require_duckdb() {
  if ! command -v duckdb >/dev/null 2>&1; then
    echo "error: duckdb CLI not found in PATH" >&2
    exit 1
  fi
}

validate_ident() {
  local name="$1"
  if [[ ! "$name" =~ ^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$ ]]; then
    echo "error: invalid table identifier: $name" >&2
    exit 1
  fi
}

validate_int() {
  local val="$1" label="$2" min="$3"
  if [[ ! "$val" =~ ^[0-9]+$ ]] || (( val < min )); then
    echo "error: $label must be an integer >= $min (got: $val)" >&2
    exit 1
  fi
}

validate_float() {
  local val="$1" label="$2"
  if [[ ! "$val" =~ ^-?[0-9]+(\.[0-9]+)?$ ]]; then
    echo "error: $label must be a number (got: $val)" >&2
    exit 1
  fi
}

cmd_init() {
  local out="demo.duckdb"
  local users=200000
  local hist_end
  hist_end="$(date -u +%Y-%m-%dT00:00:00Z)"
  local seed="0.42"
  local force=0

  while [[ $# -gt 0 ]]; do
    case "$1" in
      -o|--out) out="$2"; shift 2 ;;
      -n|--users) users="$2"; shift 2 ;;
      --historical-end) hist_end="$2"; shift 2 ;;
      --seed) seed="$2"; shift 2 ;;
      --force) force=1; shift ;;
      -h|--help) usage; exit 0 ;;
      *) echo "error: unknown option: $1" >&2; usage >&2; exit 1 ;;
    esac
  done

  validate_int "$users" "--users" 100
  validate_float "$seed" "--seed"

  if [[ -e "$out" ]]; then
    if (( force == 1 )); then
      rm -f "$out" "${out}.wal"
    else
      echo "error: $out already exists (pass --force to overwrite)" >&2
      exit 1
    fi
  fi

  echo "Generating realistic historical seed in $out (21d users=$users, historical_end=$hist_end, seed=$seed)..."

  duckdb -batch -bail "$out" >/dev/null <<SQL
SELECT setseed(${seed});

-- Realistic user-level historical panel for 7 / 14 / 21 days.
-- Characteristics:
--   * Sub-linear user accumulation across 7d / 14d / 21d (repeat visitors)
--   * Latent user propensity (new/light/core/whale segments)
--   * Zero-inflated, heavy-tailed log-normal revenue (ARPU) + occasional whales
--   * Pre-period covariate (pre_metric: 90-day baseline) correlated with metric for realistic CUPED
CREATE TEMP TABLE _hist_users AS
WITH raw AS (
    SELECT
        i,
        'u' || lpad(i::VARCHAR, 7, '0') AS user_id,
        -- Latent propensity z ~ N(0, 1) via Box-Muller
        sqrt(-2.0 * ln(greatest(random(), 1e-12))) * cos(2.0 * pi() * random()) AS z,
        -- First visit day in [0, 21), skewed so ~50% arrive in week 1, ~78% by week 2
        floor(21.0 * pow(random(), 1.6))::INTEGER AS first_seen_day,
        -- 80% returning users have pre-period activity; 20% are brand new (pre_metric = 0)
        (random() < 0.80) AS is_returning,
        -- 0.3% whale multiplier flag (high-spending loyalists)
        (random() < 0.003) AS is_whale,
        -- Independent normals for weekly spend noise & pre-period noise
        sqrt(-2.0 * ln(greatest(random(), 1e-12))) * cos(2.0 * pi() * random()) AS eps_pre,
        sqrt(-2.0 * ln(greatest(random(), 1e-12))) * cos(2.0 * pi() * random()) AS eps_w1,
        sqrt(-2.0 * ln(greatest(random(), 1e-12))) * cos(2.0 * pi() * random()) AS eps_w2,
        sqrt(-2.0 * ln(greatest(random(), 1e-12))) * cos(2.0 * pi() * random()) AS eps_w3,
        random() AS u_pre,
        random() AS u_w1,
        random() AS u_w2,
        random() AS u_w3
    FROM range(${users}) AS t(i)
),
weekly AS (
    SELECT
        user_id,
        first_seen_day,
        -- Pre-period: 90-day baseline spend before historical window (smoother than 1 week, strong CUPED signal)
        CASE
            WHEN NOT is_returning THEN 0.0
            WHEN u_pre < (1.0 / (1.0 + exp(-(-0.4 + 1.35 * z)))) THEN
                round(
                    exp(3.9 + 0.95 * z + 0.35 * eps_pre)
                    * CASE WHEN is_whale THEN 4.5 ELSE 1.0 END,
                    2
                )
            ELSE 0.0
        END AS pre_rev,
        -- Pre-period CVR covariate: prior 90-day engagement / visit-days score
        CASE
            WHEN NOT is_returning THEN 0.0
            ELSE round(greatest(0.0, 2.0 + 2.2 * z + 0.8 * eps_pre), 2)
        END AS pre_cvr,
        -- Week 1 (days 0..6) spend & conversion (only if user has arrived by day 6)
        CASE
            WHEN first_seen_day < 7 AND u_w1 < (1.0 / (1.0 + exp(-(-2.85 + 1.35 * z)))) THEN
                round(
                    exp(3.2 + 0.70 * z + 0.40 * eps_w1)
                    * CASE WHEN is_whale THEN 4.5 ELSE 1.0 END,
                    2
                )
            ELSE 0.0
        END AS rev_w1,
        -- Week 2 (days 7..13) spend & conversion
        CASE
            WHEN first_seen_day < 14 AND u_w2 < (1.0 / (1.0 + exp(-(-2.85 + 1.35 * z)))) THEN
                round(
                    exp(3.2 + 0.70 * z + 0.40 * eps_w2)
                    * CASE WHEN is_whale THEN 4.5 ELSE 1.0 END,
                    2
                )
            ELSE 0.0
        END AS rev_w2,
        -- Week 3 (days 14..20) spend & conversion
        CASE
            WHEN u_w3 < (1.0 / (1.0 + exp(-(-2.85 + 1.35 * z)))) THEN
                round(
                    exp(3.2 + 0.70 * z + 0.40 * eps_w3)
                    * CASE WHEN is_whale THEN 4.5 ELSE 1.0 END,
                    2
                )
            ELSE 0.0
        END AS rev_w3
    FROM raw
)
SELECT * FROM weekly;

-- 1) Mean metric tables: ARPU / Revenue per user
CREATE TABLE historical (
    duration_days INTEGER NOT NULL,
    cutoff_at TIMESTAMPTZ NOT NULL,
    user_id VARCHAR NOT NULL,
    metric DOUBLE NOT NULL,
    pre_metric DOUBLE NOT NULL,
    PRIMARY KEY (duration_days, cutoff_at, user_id)
);

INSERT INTO historical
SELECT 7, TIMESTAMPTZ '${hist_end}', user_id, rev_w1, pre_rev
FROM _hist_users WHERE first_seen_day < 7
UNION ALL
SELECT 14, TIMESTAMPTZ '${hist_end}', user_id, round(rev_w1 + rev_w2, 2), pre_rev
FROM _hist_users WHERE first_seen_day < 14
UNION ALL
SELECT 21, TIMESTAMPTZ '${hist_end}', user_id, round(rev_w1 + rev_w2 + rev_w3, 2), pre_rev
FROM _hist_users;

CREATE TABLE observed (
    duration_days INTEGER NOT NULL,
    cutoff_at TIMESTAMPTZ NOT NULL,
    user_id VARCHAR NOT NULL,
    metric DOUBLE NOT NULL,
    pre_metric DOUBLE,
    actual_group INTEGER NOT NULL,
    daily_values DOUBLE[],
    PRIMARY KEY (duration_days, cutoff_at, user_id)
);

-- 2) Binary metric tables: Cumulative Conversion Rate (CVR, 0 or 1)
CREATE TABLE historical_cvr (
    duration_days INTEGER NOT NULL,
    cutoff_at TIMESTAMPTZ NOT NULL,
    user_id VARCHAR NOT NULL,
    metric DOUBLE NOT NULL,
    pre_metric DOUBLE NOT NULL,
    PRIMARY KEY (duration_days, cutoff_at, user_id)
);

INSERT INTO historical_cvr
SELECT 7, TIMESTAMPTZ '${hist_end}', user_id, CASE WHEN rev_w1 > 0 THEN 1.0 ELSE 0.0 END, pre_cvr
FROM _hist_users WHERE first_seen_day < 7
UNION ALL
SELECT 14, TIMESTAMPTZ '${hist_end}', user_id, CASE WHEN (rev_w1 + rev_w2) > 0 THEN 1.0 ELSE 0.0 END, pre_cvr
FROM _hist_users WHERE first_seen_day < 14
UNION ALL
SELECT 21, TIMESTAMPTZ '${hist_end}', user_id, CASE WHEN (rev_w1 + rev_w2 + rev_w3) > 0 THEN 1.0 ELSE 0.0 END, pre_cvr
FROM _hist_users;

CREATE TABLE observed_cvr (
    duration_days INTEGER NOT NULL,
    cutoff_at TIMESTAMPTZ NOT NULL,
    user_id VARCHAR NOT NULL,
    metric DOUBLE NOT NULL,
    pre_metric DOUBLE,
    actual_group INTEGER NOT NULL,
    daily_values DOUBLE[],
    PRIMARY KEY (duration_days, cutoff_at, user_id)
);

DROP TABLE _hist_users;
SQL

  echo ""
  echo "=== Summary: historical (mean / ARPU) ==="
  duckdb -batch -bail -readonly "$out" -c "
SELECT
    duration_days AS days,
    count(*) AS users,
    round(avg(metric), 3) AS mean,
    round(stddev_samp(metric), 3) AS sd,
    round(100.0 * avg(CASE WHEN metric > 0 THEN 1.0 ELSE 0.0 END), 2) AS nonzero_pct,
    round(corr(metric, pre_metric), 3) AS corr_pre,
    round(100.0 * pow(corr(metric, pre_metric), 2), 1) AS cuped_vr_pct
FROM historical
GROUP BY duration_days
ORDER BY duration_days;
"

  echo ""
  echo "=== Summary: historical_cvr (binary / CVR) ==="
  duckdb -batch -bail -readonly "$out" -c "
SELECT
    duration_days AS days,
    count(*) AS users,
    round(100.0 * avg(metric), 2) AS cvr_pct,
    round(corr(metric, pre_metric), 3) AS corr_pre,
    round(100.0 * pow(corr(metric, pre_metric), 2), 1) AS cuped_vr_pct
FROM historical_cvr
GROUP BY duration_days
ORDER BY duration_days;
"
}

cmd_observed() {
  local state_file=""
  local out=""
  local table=""
  local salt=""
  local start=""
  local days=""
  local groups=""
  local metric_type=""
  local users=200000
  local effects=""
  local srm_drop="0"
  local seed="0.73"

  while [[ $# -gt 0 ]]; do
    case "$1" in
      --state) state_file="$2"; shift 2 ;;
      -o|--out) out="$2"; shift 2 ;;
      --table) table="$2"; shift 2 ;;
      --salt) salt="$2"; shift 2 ;;
      --start) start="$2"; shift 2 ;;
      --days) days="$2"; shift 2 ;;
      --groups) groups="$2"; shift 2 ;;
      --metric-type) metric_type="$2"; shift 2 ;;
      -n|--users) users="$2"; shift 2 ;;
      --effects) effects="$2"; shift 2 ;;
      --srm-drop) srm_drop="$2"; shift 2 ;;
      --seed) seed="$2"; shift 2 ;;
      -h|--help) usage; exit 0 ;;
      *) echo "error: unknown option: $1" >&2; usage >&2; exit 1 ;;
    esac
  done

  if [[ -n "$state_file" ]]; then
    if [[ ! -f "$state_file" ]]; then
      echo "error: state file not found: $state_file" >&2
      exit 1
    fi
    local escaped_state="${state_file//\'/\'\'}"
    local meta
    meta="$(duckdb -batch -bail -noheader -csv :memory: -c "
      WITH raw AS (SELECT content AS j FROM read_text('${escaped_state}'))
      SELECT
        json_extract_string(j, '$.plan.database'),
        json_extract_string(j, '$.plan.observed_table'),
        json_extract_string(j, '$.plan.salt'),
        json_extract_string(j, '$.plan.start'),
        json_extract_string(j, '$.plan.look2_days'),
        json_extract_string(j, '$.plan.groups'),
        json_extract_string(j, '$.plan.metric_type')
      FROM raw;
    ")"
    IFS=',' read -r s_db s_tbl s_salt s_start s_days s_groups s_mtype <<< "$meta"
    out="${out:-$s_db}"
    table="${table:-$s_tbl}"
    salt="${salt:-$s_salt}"
    start="${start:-$s_start}"
    days="${days:-$s_days}"
    groups="${groups:-$s_groups}"
    metric_type="${metric_type:-$s_mtype}"
  fi

  out="${out:-demo.duckdb}"
  table="${table:-observed}"
  days="${days:-14}"
  groups="${groups:-2}"
  metric_type="${metric_type:-mean}"

  if [[ ! -f "$out" ]]; then
    echo "error: DuckDB file not found: $out (run init first)" >&2
    exit 1
  fi
  if [[ -z "$salt" || ! "$salt" =~ ^[0-9a-fA-F]{32}$ ]]; then
    echo "error: --salt must be a 32-char hex string (or pass --state FILE)" >&2
    exit 1
  fi
  if [[ -z "$start" ]]; then
    echo "error: --start TIMESTAMPTZ is required (or pass --state FILE)" >&2
    exit 1
  fi
  if [[ "$days" != "7" && "$days" != "14" && "$days" != "21" ]]; then
    echo "error: --days must be 7, 14, or 21 (got: $days)" >&2
    exit 1
  fi
  if [[ "$metric_type" != "mean" && "$metric_type" != "binary" ]]; then
    echo "error: --metric-type must be mean or binary (got: $metric_type)" >&2
    exit 1
  fi

  validate_ident "$table"
  validate_int "$groups" "--groups" 2
  validate_int "$users" "--users" 100
  validate_float "$srm_drop" "--srm-drop"
  validate_float "$seed" "--seed"

  local look1_days=$(( (days + 1) / 2 ))

  # Build per-group relative lift VALUES table
  local -a eff_arr=()
  if [[ -n "$effects" ]]; then
    IFS=',' read -r -a eff_arr <<< "$effects"
    if (( ${#eff_arr[@]} != groups )); then
      echo "error: --effects count (${#eff_arr[@]}) must match --groups ($groups)" >&2
      exit 1
    fi
  else
    eff_arr+=(0.0)
    for (( g=1; g<groups; g++ )); do
      if (( g == 1 )); then
        eff_arr+=(0.03)
      else
        eff_arr+=(0.01)
      fi
    done
  fi

  local lift_values=""
  for (( g=0; g<groups; g++ )); do
    validate_float "${eff_arr[$g]}" "--effects[$g]"
    if [[ -n "$lift_values" ]]; then
      lift_values+=", "
    fi
    lift_values+="(${g}, ${eff_arr[$g]}::DOUBLE)"
  done

  echo "Populating $table in $out (users=$users, look1=${look1_days}d, look2=${days}d, groups=$groups, metric_type=$metric_type, effects=${eff_arr[*]}, srm_drop=$srm_drop)..."

  # Quote table identifier (supports table or schema.table)
  local quoted_table
  if [[ "$table" == *.* ]]; then
    quoted_table="\"${table%%.*}\".\"${table#*.}\""
  else
    quoted_table="\"${table}\""
  fi

  duckdb -batch -bail "$out" >/dev/null <<SQL
SELECT setseed(${seed});

CREATE TABLE IF NOT EXISTS ${quoted_table} (
    duration_days INTEGER NOT NULL,
    cutoff_at TIMESTAMPTZ NOT NULL,
    user_id VARCHAR NOT NULL,
    metric DOUBLE NOT NULL,
    pre_metric DOUBLE,
    actual_group INTEGER NOT NULL,
    PRIMARY KEY (duration_days, cutoff_at, user_id)
);

-- Databases initialized before daily reporting may still contain other experiments.
ALTER TABLE ${quoted_table} ADD COLUMN IF NOT EXISTS daily_values DOUBLE[];

-- Remove existing rows for these exact cutoffs so re-running is idempotent
DELETE FROM ${quoted_table}
WHERE (duration_days = ${look1_days} AND cutoff_at = TIMESTAMPTZ '${start}' + ${look1_days} * INTERVAL '24 hours')
   OR (duration_days = ${days} AND cutoff_at = TIMESTAMPTZ '${start}' + ${days} * INTERVAL '24 hours');

CREATE TEMP TABLE _lifts (grp INTEGER, lift DOUBLE);
INSERT INTO _lifts VALUES ${lift_values};

CREATE TEMP TABLE _obs_users AS
WITH raw AS (
    SELECT
        i,
        'exp_u' || lpad(i::VARCHAR, 7, '0') AS user_id,
        sqrt(-2.0 * ln(greatest(random(), 1e-12))) * cos(2.0 * pi() * random()) AS z,
        -- Arrival day in [0, look2_days)
        floor(${days}.0 * pow(random(), 1.55))::INTEGER AS first_seen_day,
        (random() < 0.80) AS is_returning,
        (random() < 0.003) AS is_whale,
        sqrt(-2.0 * ln(greatest(random(), 1e-12))) * cos(2.0 * pi() * random()) AS eps_pre,
        sqrt(-2.0 * ln(greatest(random(), 1e-12))) * cos(2.0 * pi() * random()) AS eps_p1,
        sqrt(-2.0 * ln(greatest(random(), 1e-12))) * cos(2.0 * pi() * random()) AS eps_p2,
        random() AS u_pre,
        random() AS u_p1,
        random() AS u_p2,
        random() AS u_srm
    FROM range(${users}) AS t(i)
),
assigned AS (
    SELECT
        r.*,
        -- Exact abflow SHA-256 assignment formula (internal/abflow/assignment.go)
        ((CAST('0x' || substr(sha256('${salt}:' || CAST(r.user_id AS VARCHAR)), 1, 15) AS BIGINT) % 10000) * ${groups} // 10000)::INTEGER AS actual_group
    FROM raw r
),
filtered AS (
    SELECT
        a.*,
        l.lift
    FROM assigned a
    JOIN _lifts l ON l.grp = a.actual_group
    WHERE NOT (a.actual_group = 1 AND ${srm_drop}::DOUBLE > 0 AND a.u_srm < ${srm_drop}::DOUBLE)
),
metrics AS (
    SELECT
        user_id,
        first_seen_day,
        actual_group,
        -- Pre-period covariate (strictly before experiment start, unaffected by treatment lift)
        CASE
            WHEN '${metric_type}' = 'binary' THEN
                CASE
                    WHEN NOT is_returning THEN 0.0
                    ELSE round(greatest(0.0, 2.0 + 2.2 * z + 0.8 * eps_pre), 2)
                END
            ELSE
                CASE
                    WHEN NOT is_returning THEN 0.0
                    WHEN u_pre < (1.0 / (1.0 + exp(-(-0.4 + 1.35 * z)))) THEN
                        round(exp(3.9 + 0.95 * z + 0.35 * eps_pre) * CASE WHEN is_whale THEN 4.5 ELSE 1.0 END, 2)
                    ELSE 0.0
                END
        END AS pre_metric,
        -- Period 1 (0 .. look1_days-1): apply relative lift to conversion propensity & spend
        CASE
            WHEN first_seen_day < ${look1_days}
             AND u_p1 < least(0.999, (1.0 / (1.0 + exp(-(-2.85 + 1.35 * z)))) * (1.0 + CASE WHEN '${metric_type}' = 'binary' THEN lift ELSE lift * 0.5 END))
            THEN
                CASE
                    WHEN '${metric_type}' = 'binary' THEN 1.0
                    ELSE round(
                        exp(3.2 + 0.70 * z + 0.40 * eps_p1)
                        * (1.0 + lift * 0.5)
                        * CASE WHEN is_whale THEN 4.5 ELSE 1.0 END,
                        2
                    )
                END
            ELSE 0.0
        END AS m_p1,
        -- Period 2 (look1_days .. look2_days-1): incremental activity
        CASE
            WHEN u_p2 < least(0.999, (1.0 / (1.0 + exp(-(-2.85 + 1.35 * z)))) * (1.0 + CASE WHEN '${metric_type}' = 'binary' THEN lift ELSE lift * 0.5 END))
            THEN
                CASE
                    WHEN '${metric_type}' = 'binary' THEN 1.0
                    ELSE round(
                        exp(3.2 + 0.70 * z + 0.40 * eps_p2)
                        * (1.0 + lift * 0.5)
                        * CASE WHEN is_whale THEN 4.5 ELSE 1.0 END,
                        2
                    )
                END
            ELSE 0.0
        END AS m_p2
    FROM filtered
),
purchase_days AS (
    -- Place each period's purchase on or after arrival without changing the seeded draws.
    SELECT *,
        CASE WHEN first_seen_day < ${look1_days} THEN
            first_seen_day + hash('purchase 1', user_id) % (${look1_days} - first_seen_day)
        END AS day_p1,
        greatest(first_seen_day, ${look1_days})
            + hash('purchase 2', user_id) % (${days} - greatest(first_seen_day, ${look1_days})) AS day_p2
    FROM metrics
)
SELECT *,
    list_transform(range(${days}), lambda day: CASE
        WHEN day < first_seen_day THEN NULL
        WHEN day = day_p1 THEN m_p1
        WHEN day = day_p2 THEN m_p2
        ELSE 0.0 END) AS daily_values
FROM purchase_days;

-- Insert look1 (cumulative 0 .. look1_days)
INSERT INTO ${quoted_table} (duration_days, cutoff_at, user_id, metric, pre_metric, actual_group, daily_values)
SELECT
    ${look1_days},
    TIMESTAMPTZ '${start}' + ${look1_days} * INTERVAL '24 hours',
    user_id,
    m_p1,
    pre_metric,
    actual_group,
    daily_values[1:${look1_days}]
FROM _obs_users
WHERE first_seen_day < ${look1_days};

-- Insert look2 (cumulative 0 .. look2_days; superset of look1 users)
INSERT INTO ${quoted_table} (duration_days, cutoff_at, user_id, metric, pre_metric, actual_group, daily_values)
SELECT
    ${days},
    TIMESTAMPTZ '${start}' + ${days} * INTERVAL '24 hours',
    user_id,
    CASE
        WHEN '${metric_type}' = 'binary' THEN least(1.0, m_p1 + m_p2)
        ELSE round(m_p1 + m_p2, 2)
    END,
    pre_metric,
    actual_group,
    daily_values
FROM _obs_users;

DROP TABLE _obs_users;
DROP TABLE _lifts;
SQL

  echo ""
  echo "=== Summary: ${table} ==="
  duckdb -batch -bail -readonly "$out" -c "
SELECT
    duration_days AS days,
    cutoff_at,
    actual_group AS grp,
    count(*) AS n,
    round(avg(metric), 4) AS mean,
    round(stddev_samp(metric), 4) AS sd,
    round(corr(metric, pre_metric), 3) AS corr_pre
FROM ${quoted_table}
WHERE (duration_days = ${look1_days} AND cutoff_at = TIMESTAMPTZ '${start}' + ${look1_days} * INTERVAL '24 hours')
   OR (duration_days = ${days} AND cutoff_at = TIMESTAMPTZ '${start}' + ${days} * INTERVAL '24 hours')
GROUP BY duration_days, cutoff_at, actual_group
ORDER BY duration_days, actual_group;
"
}

main() {
  require_duckdb
  if [[ $# -eq 0 ]]; then
    cmd_init
    exit 0
  fi
  case "$1" in
    init) shift; cmd_init "$@" ;;
    observed) shift; cmd_observed "$@" ;;
    -h|--help) usage; exit 0 ;;
    -*) cmd_init "$@" ;;
    *) echo "error: unknown subcommand: $1" >&2; usage >&2; exit 1 ;;
  esac
}

main "$@"
