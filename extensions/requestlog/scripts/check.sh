#!/usr/bin/env bash
# Run from any directory after syncing upstream. Database DSNs are optional.
set -euo pipefail
cd "$(dirname "$0")/../../.."
for source in router/main.go middleware/logger.go relay/responses_websocket.go relay/channel/openai/relay_realtime.go relay/helper/common.go web/src/features/usage-logs/index.tsx; do
  if ! rg -q 'requestlog extension' "$source"; then
    echo "Missing request log integration in $source" >&2
    exit 1
  fi
done
go test ./extensions/requestlog ./router ./relay ./relay/channel/openai ./relay/helper ./middleware
(
  cd web
  bunx vitest run src/features/request-logs/__tests__
  bun check -b
  bunx oxlint -c .oxlintrc.json src/features/request-logs src/features/usage-logs/index.tsx
  bunx oxfmt --check src/features/request-logs src/features/usage-logs/index.tsx
  bun run build
)
