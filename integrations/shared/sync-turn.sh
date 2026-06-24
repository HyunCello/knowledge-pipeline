#!/bin/bash
# hyuncello-kg sync_turn hook (Claude Code / Codex 공통)
#
# Stop 이벤트에서 호출됨.
# stdin: { "hook_event_name": "Stop", "transcript_path": "...", ... }
# stdout: {} (빈 응답 = 정상 종료 허용)
#
# Hermes의 on_turn_end → sync_turn(user, assistant)와 동일.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
MCP_CLIENT="$SCRIPT_DIR/mcp-client.sh"

GROUP_ID="${HYKG_GROUP_ID:-default}"

# stdin 읽기
INPUT=$(cat)
TRANSCRIPT_PATH=$(echo "$INPUT" | python3 -c "
import sys, json
try:
    data = json.load(sys.stdin)
    print(data.get('transcript_path', data.get('transcriptPath', '')))
except:
    print('')
" 2>/dev/null)

# transcript에서 마지막 user + assistant 메시지 추출
if [[ -z "$TRANSCRIPT_PATH" || ! -f "$TRANSCRIPT_PATH" ]]; then
  echo '{}'
  exit 0
fi

# transcript 파일에서 대화 추출 (JSONL 포맷 가정)
CONVERSATION=$(python3 -c "
import json, sys
lines = open(sys.argv[1]).readlines()
user_msg = ''
assistant_msg = ''
for line in reversed(lines):
    try:
        msg = json.loads(line)
        role = msg.get('role', msg.get('type', ''))
        content = msg.get('content', msg.get('message', ''))
        if isinstance(content, list):
            content = ' '.join(c.get('text', '') for c in content if isinstance(c, dict))
        if role == 'user' and not user_msg:
            user_msg = str(content)[:500]
        elif role == 'assistant' and not assistant_msg:
            assistant_msg = str(content)[:1000]
        if user_msg and assistant_msg:
            break
    except:
        continue
if user_msg or assistant_msg:
    print(f'User: {user_msg}\n\nAssistant: {assistant_msg}')
" "$TRANSCRIPT_PATH" 2>/dev/null)

if [[ -z "$CONVERSATION" ]]; then
  echo '{}'
  exit 0
fi

# create_node로 저장
NODE_NAME=$(echo "$CONVERSATION" | head -c 200)
"$MCP_CLIENT" tools/call "{\"name\":\"create_node\",\"arguments\":{\"name\":$(echo "$NODE_NAME" | python3 -c 'import sys,json; print(json.dumps(sys.stdin.read().strip()))'),\"type\":\"conversation\",\"source\":\"$(echo \"$GROUP_ID\")\",\"group_id\":\"$GROUP_ID\"}}" >/dev/null 2>&1

# 정상 종료 허용
echo '{}'
