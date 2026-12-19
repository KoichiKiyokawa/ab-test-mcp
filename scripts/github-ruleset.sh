#!/usr/bin/env bash
set -euo pipefail

# main のルールセットを .github/rulesets/main.json と比べる（diff）か、ファイルの内容で置き換える（apply）。
# Usage: scripts/github-ruleset.sh diff|apply
# Requires `gh`（apply にはリポジトリの管理者権限）and `jq` in PATH.

cd "$(dirname "$0")/.."

ruleset_id=29281789
file=.github/rulesets/main.json
endpoint="repos/{owner}/{repo}/rulesets/$ruleset_id"

current() {
  gh api "$endpoint" | jq -S '{name, target, enforcement, bypass_actors, conditions, rules}'
}

compare() {
  if diff -u --label github <(current) --label "$file" <(jq -S . "$file"); then
    echo "差分はありません。"
  else
    return 1
  fi
}

case "${1:-}" in
  diff)
    compare
    ;;
  apply)
    gh api -X PUT "$endpoint" --input "$file" > /dev/null
    compare
    ;;
  *)
    echo "Usage: $0 diff|apply" >&2
    exit 2
    ;;
esac
