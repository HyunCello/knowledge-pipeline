#!/bin/bash
# hyuncello-kg prefetch hook (Claude Code / Codex 공통)
#
# UserPromptSubmit 이벤트에서 호출됨.
# stdin: { "hook_event_name": "UserPromptSubmit", "prompt": "...", ... }
# stdout: { "hookSpecificOutput": { "hookEventName": "UserPromptSubmit", "additionalContext": "..." } }
#
# Hermes의 on_turn_start → prefetch(query)와 동일.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
MCP_CLIENT="$SCRIPT_DIR/mcp-client.sh"

GROUP_ID="${HYKG_GROUP_ID:-default}"
TOP_K="${HYKG_TOP_K:-5}"

# stdin 읽기
INPUT=$(cat)
PROMPT=$(echo "$INPUT" | python3 -c "
import sys, json
try:
    data = json.load(sys.stdin)
    print(data.get('prompt', data.get('user_prompt', '')))
except:
    print('')
" 2>/dev/null)

# 빈 프롬프트면 패스
if [[ -z "$PROMPT" || ${#PROMPT} -lt 2 ]]; then
  echo '{}'
  exit 0
fi

# get_context 호출
CONTEXT=$("$MCP_CLIENT" tools/call "{\"name\":\"get_context\",\"arguments\":{\"query\":$(echo "$PROMPT" | python3 -c 'import sys,json; print(json.dumps(sys.stdin.read().strip()))'),\"top_k\":$TOP_K,\"group_id\":\"$GROUP_ID\",\"format\":\"default\"}}" 2>/dev/null)

if [[ -z "$CONTEXT" ]]; then
  echo '{}'
  exit 0
fi

# additionalContext로 반환
python3 -c "
import json, sys
context = sys.argv[1]
print(json.dumps({
    'hookSpecificOutput': {
        'hookEventName': 'UserPromptSubmit',
        'additionalContext': '[Knowledge Graph Context]\n' + context
    }
}))
" "$CONTEXT"
