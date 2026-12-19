#!/usr/bin/env bash
set -euo pipefail

# Gremlins の JSON 出力から、スコアと生き残った変異体の一覧を Markdown で出力します。
# Usage: scripts/mutation-summary.sh <gremlins.json> [見出し]
# Requires `jq` in PATH.

if [[ $# -lt 1 || ! -f $1 ]]; then
  echo "Usage: $0 <gremlins.json> [title]" >&2
  exit 2
fi

jq -r --arg title "${2:-ミューテーションテスト}" '
  def pct: (. * 100 | round) / 100 | tostring + "%";
  [.files[] as $f | $f.mutations[] | select(.status == "LIVED")
    | "| `\($f.file_name):\(.line):\(.column)` | \(.type) |"] as $lived
  | "## \($title)",
    "",
    "| 指標 | 値 |",
    "| --- | --- |",
    "| テスト効力（KILLED ÷ (KILLED + LIVED)） | \(.test_efficacy | pct) |",
    "| 変異体のカバー率 | \(.mutations_coverage | pct) |",
    "| KILLED / LIVED / NOT COVERED | \(.mutants_killed) / \(.mutants_lived) / \(.mutants_not_covered) |",
    "| 実行時間 | \(.elapsed_time | round) 秒 |",
    "",
    if ($lived | length) == 0 then "生き残った変異体はありません。"
    else
      "<details><summary>生き残った変異体（\($lived | length) 件）</summary>",
      "",
      "| 位置 | 種類 |",
      "| --- | --- |",
      $lived[],
      "",
      "</details>"
    end
' "$1"
