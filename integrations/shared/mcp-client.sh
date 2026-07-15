#!/bin/bash
# hyuncello-kg MCP 클라이언트 — Claude Code / Codex hooks 공통
#
# 사용: mcp-client.sh <method> <json_params>
# 예:   mcp-client.sh tools/call '{"name":"get_context","arguments":{"query":"로봇"}}'

set -euo pipefail

MCP_URL="${HYKG_MCP_URL:-http://127.0.0.1:9100/mcp}"
AUTH_TOKEN="${HYKG_AUTH_TOKEN:-}"
SESSION_FILE="/tmp/hykg-mcp-session"

# 세션 ID 로드
SESSION_ID=""
if [[ -f "$SESSION_FILE" ]]; then
  SESSION_ID=$(cat "$SESSION_FILE")
fi

# initialize (최초 1회)
if [[ -z "$SESSION_ID" ]]; then
  AUTH_HEADER=()
  if [[ -n "$AUTH_TOKEN" ]]; then
    AUTH_HEADER=(-H "Authorization: Bearer $AUTH_TOKEN")
  fi
  INIT_RESP=$(curl -sS -D /tmp/hykg-mcp-headers \
    -X POST "$MCP_URL" \
    -H "Content-Type: application/json" \
    -H "Accept: application/json, text/event-stream" \
    "${AUTH_HEADER[@]}" \
    -d '{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"hyuncello-kg-hook","version":"1.0.0"}}}')
  
  SESSION_ID=$(grep -i "^mcp-session-id:" /tmp/hykg-mcp-headers | tr -d '\r' | awk '{print $2}')
  if [[ -n "$SESSION_ID" ]]; then
    echo "$SESSION_ID" > "$SESSION_FILE"
  fi
fi

METHOD="${1:-}"
DEFAULT_PARAMS="{}"
PARAMS="${2:-$DEFAULT_PARAMS}"

if [[ -z "$METHOD" ]]; then
  echo "Usage: mcp-client.sh <method> <json_params>" >&2
  exit 1
fi

# tools/call 등 실제 호출
AUTH_HEADER=()
if [[ -n "$AUTH_TOKEN" ]]; then
  AUTH_HEADER=(-H "Authorization: Bearer $AUTH_TOKEN")
fi
RESP=$(curl -sS -X POST "$MCP_URL" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  "${AUTH_HEADER[@]}" \
  ${SESSION_ID:+-H "Mcp-Session-Id: $SESSION_ID"} \
  -d "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"$METHOD\",\"params\":$PARAMS}")

# 결과에서 text content 추출
echo "$RESP" | python3 -c "
import sys, json
try:
    data = json.load(sys.stdin)
    if 'result' in data and 'content' in data['result']:
        for item in data['result']['content']:
            if item.get('type') == 'text':
                print(item['text'])
    elif 'error' in data:
        print(f'Error: {data[\"error\"]}', file=sys.stderr)
except Exception as e:
    print(f'Parse error: {e}', file=sys.stderr)
" 2>/dev/null
