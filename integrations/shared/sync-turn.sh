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

# transcript 파일에서 대화 추출 (JSONL 포맷)
# Claude Code transcript 구조:
#   {"role":"user","content":[{"type":"text","text":"질문"}]}
#   {"role":"assistant","content":[{"type":"text","text":"답변"},{"type":"tool_use","id":"...","name":"Bash","input":{...}}]}
#   {"role":"user","content":[{"type":"tool_result","tool_use_id":"...","content":[{"type":"text","text":"결과"}]}]}
#
# 추출 규칙:
#   - type=="text" → text 필드 그대로
#   - type=="tool_use" → "[Tool: {name}]" 요약 (input은 버림)
#   - type=="tool_result" → 내부 content에서 text만 재귀 추출
#   - str() 덤프 금지, 의미 있는 텍스트만
CONVERSATION=$(python3 -c "
import json, sys

def extract_text(content):
    '''content (str | list) 에서 의미 있는 텍스트만 추출.'''
    if isinstance(content, str):
        return content
    if not isinstance(content, list):
        return ''
    parts = []
    for block in content:
        if not isinstance(block, dict):
            continue
        btype = block.get('type', '')
        if btype == 'text':
            parts.append(block.get('text', ''))
        elif btype == 'tool_use':
            # 도구 호출은 요약만 (input 버림)
            name = block.get('name', 'unknown')
            parts.append(f'[Tool: {name}]')
        elif btype == 'tool_result':
            # tool_result의 content는 str 또는 list
            inner = block.get('content', '')
            if isinstance(inner, str):
                # 에러 메시지 등 단순 문자열
                if inner.strip():
                    parts.append(f'[Result: {inner[:200]}]')
            elif isinstance(inner, list):
                # nested content array
                for sub in inner:
                    if isinstance(sub, dict) and sub.get('type') == 'text':
                        text = sub.get('text', '')
                        if text:
                            parts.append(f'[Result: {text[:200]}]')
    return ' '.join(p for p in parts if p)

lines = open(sys.argv[1]).readlines()
user_msg = ''
assistant_msg = ''
for line in reversed(lines):
    try:
        msg = json.loads(line)
    except:
        continue
    role = msg.get('role', msg.get('type', ''))
    content = msg.get('content', msg.get('message', ''))
    text = extract_text(content).strip()
    if not text:
        continue
    # tool_result만 있는 user 메시지는 skip (도구 결과 = 대화 아님)
    if role == 'user' and not user_msg:
        # tool_result 블록만 있는지 확인
        is_tool_result_only = (
            isinstance(content, list) and
            all(b.get('type') == 'tool_result' for b in content if isinstance(b, dict))
        )
        if not is_tool_result_only:
            user_msg = text[:500]
    elif role == 'assistant' and not assistant_msg:
        assistant_msg = text[:1000]
    if user_msg and assistant_msg:
        break

if user_msg or assistant_msg:
    parts = []
    if user_msg:
        parts.append(f'User: {user_msg}')
    if assistant_msg:
        parts.append(f'Assistant: {assistant_msg}')
    print('\\n\\n'.join(parts))
" "$TRANSCRIPT_PATH" 2>/dev/null)

if [[ -z "$CONVERSATION" ]]; then
  echo '{}'
  exit 0
fi

# create_chunk로 저장 (3-tier pipeline: pending → queued → processed)
"$MCP_CLIENT" tools/call "{\"name\":\"create_chunk\",\"arguments\":{\"content\":$(echo "$CONVERSATION" | python3 -c 'import sys,json; print(json.dumps(sys.stdin.read().strip()))'),\"source\":\"$GROUP_ID\",\"group_id\":\"$GROUP_ID\"}}" >/dev/null 2>&1

# 정상 종료 허용
echo '{}'
