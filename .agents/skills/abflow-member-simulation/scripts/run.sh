#!/bin/sh
set -eu
if { [ "$#" -ne 4 ] && [ "$#" -ne 6 ]; } || [ ! -f internal/mcp/mcp.go ]; then
  echo "リポジトリのルートから $0 SCENARIO_JSON SAMPLE_DIR PORT OUT_DIR [IMAGE_A IMAGE_B] を実行してください。" >&2
  exit 2
fi
umask 077
unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy NODE_USE_ENV_PROXY
# Project-local mise shims lose their configuration in the temporary working directory.
for tool in go duckdb; do
  case "$(command -v "$tool" || true)" in
    */shims/*|"")
      if bin=$(mise which "$tool" 2>/dev/null); then export PATH="${bin%/*}:$PATH"; fi
      ;;
  esac
done
exec node "$(dirname "$0")/simulate.mjs" "$@"
