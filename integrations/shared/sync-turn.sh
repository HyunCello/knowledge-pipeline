#!/bin/bash
# hyuncello-kg sync_turn hook (Claude Code / Codex / Kimi Code 공통)
#
# Stop 이벤트에서 호출됨.
# stdin (Claude Code): { "hook_event_name": "Stop", "transcript_path": "...", "session_id": "..." }
# stdin (Kimi Code):   { "hook_event_name": "Stop", "session_id": "...", "cwd": "...", "stop_hook_active": false }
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

# stdin에서 session_id 추출 (source_uri fallback용)
SESSION_ID=$(echo "$INPUT" | python3 -c "
import sys, json
try:
    data = json.load(sys.stdin)
    print(data.get('session_id', data.get('sessionId', '')))
except:
    print('')
" 2>/dev/null)

# stdin에서 cwd 추출 (Kimi Code 세션 파일 경로 계산용)
CWD=$(echo "$INPUT" | python3 -c "
import sys, json
try:
    data = json.load(sys.stdin)
    print(data.get('cwd', ''))
except:
    print('')
" 2>/dev/null)

# Kimi Code fallback: transcript_path가 없으면 session_id + cwd로 세션 파일 찾기
# Kimi Code 세션 경로: ~/.kimi/sessions/{md5(cwd)}/{session_id}/context.jsonl
if [[ -z "$TRANSCRIPT_PATH" || ! -f "$TRANSCRIPT_PATH" ]]; then
  if [[ -n "$SESSION_ID" && -n "$CWD" ]]; then
    KIMI_SHARE_DIR="${KIMI_SHARE_DIR:-$HOME/.kimi}"
    TRANSCRIPT_PATH=$(python3 -c "
import hashlib, os, sys
cwd = sys.argv[1]
session_id = sys.argv[2]
share_dir = os.environ.get('KIMI_SHARE_DIR', os.path.expanduser('~/.kimi'))
dir_hash = hashlib.md5(cwd.encode()).hexdigest()
path = os.path.join(share_dir, 'sessions', dir_hash, session_id, 'context.jsonl')
if os.path.isfile(path):
    print(path)
else:
    print('')
" "$CWD" "$SESSION_ID" 2>/dev/null)
  fi
fi

# 여전히 transcript 파일이 없으면 종료
if [[ -z "$TRANSCRIPT_PATH" || ! -f "$TRANSCRIPT_PATH" ]]; then
  echo '{}'
  exit 0
fi

# transcript 파일에서 대화 추출 (JSONL 포맷)
# Claude Code transcript 실제 구조 (type + message 래퍼):
#   {"type":"user","message":{"role":"user","content":"질문"}, "sessionId":"...", ...}
#   {"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"답변"}]}, ...}
#   {"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"...","signature":"..."}]}, ...}
#   {"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash","input":{...}}]}, ...}
#   {"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"...","is_error":true}]}, ...}
#
# 메타데이터 라인(type != user/assistant)은 top-level content를 가질 수 있으므로
# type 기반으로 사전 필터링. message 래퍼가 없는 구식 구조는 fallback으로 처리.
#
# 추출 규칙:
#   - type=="text" → text 필드 그대로
#   - type=="thinking" → thinking 필드 (text 아님) → [Thinking: ...]
#   - type=="tool_use" → [Tool: {name}] 요약 (input 버림)
#   - type=="tool_result" → 내부 text만 추출, is_error면 [Error: ...], 200자 제한
#   - type=="tool_reference" (tool_result 내부 중첩) → [Ref: {tool_name}]
#   - isMeta / 시스템 생성 메시지(<task-notification> 등) → skip
#   - tool_result만 있는 user 메시지 → skip (도구 결과 = 대화 아님)
#   - str() 덤프 금지, 의미 있는 텍스트만
#
# 출력: CONVERSATION<TAB>session_id (bash에서 분리 파싱)
OUTPUT=$(python3 -c "
import json, sys

def extract_text(content):
    '''content (str | list) 에서 의미 있는 텍스트만 추출.
    message.content는 str/list 모두 가능, tool_result 내부에
    tool_reference가 중첩될 수 있다.'''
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
        elif btype == 'thinking':
            # thinking은 'thinking' 필드 사용 (text 아님)
            t = block.get('thinking', '')
            if t:
                parts.append(f'[Thinking: {t[:200]}]')
        elif btype == 'tool_use':
            # 도구 호출은 요약만 (input 버림)
            name = block.get('name', 'unknown')
            parts.append(f'[Tool: {name}]')
        elif btype == 'tool_result':
            # is_error 표시
            err = block.get('is_error', False)
            prefix = '[Error: ' if err else '[Result: '
            inner = block.get('content', '')
            if isinstance(inner, str):
                if inner.strip():
                    parts.append(f'{prefix}{inner[:200]}]')
            elif isinstance(inner, list):
                # nested content array
                for sub in inner:
                    if not isinstance(sub, dict):
                        continue
                    stype = sub.get('type', '')
                    if stype == 'text':
                        text = sub.get('text', '')
                        if text:
                            parts.append(f'{prefix}{text[:200]}]')
                    elif stype == 'tool_reference':
                        # tool_reference는 도구명만 요약
                        parts.append(f'[Ref: {sub.get(\"tool_name\", \"?\")}]')
                    # image 등 다른 타입은 graceful skip
    return ' '.join(p for p in parts if p)

lines = open(sys.argv[1]).readlines()
user_msg = ''
assistant_msg = ''
session_id = ''
SYSTEM_PREFIXES = ('<task-notification', '<command-', '<local-command', '<bash-input')

for line in reversed(lines):
    try:
        msg = json.loads(line)
    except:
        continue
    # 1) type 기반 필터링: user/assistant만 처리 (메타데이터 라인 제외)
    if msg.get('type') not in ('user', 'assistant'):
        continue
    # 2) message 래퍼 언래핑 (방어적 fallback: 구식 구조도 처리)
    message = msg.get('message')
    if isinstance(message, dict):
        role = message.get('role', '')
        content = message.get('content', '')
    else:
        # fallback: top-level role/content (구식/타 포맷 대비)
        role = msg.get('role', msg.get('type', ''))
        content = msg.get('content', '')
    # 3) session_id 캡처 (아직 못 찾았으면)
    if not session_id:
        session_id = msg.get('sessionId', msg.get('session_id', ''))
    # 4) isMeta 필터링 (시스템 생성 메시지)
    if msg.get('isMeta') or (isinstance(message, dict) and message.get('isMeta')):
        continue
    text = extract_text(content).strip()
    if not text:
        continue
    # 5) 시스템 생성 메시지 접두사 필터링 (isMeta 없는 것들)
    if role == 'user' and text.startswith(SYSTEM_PREFIXES):
        continue
    # 6) tool_result-only user 메시지 skip (도구 결과 = 대화 아님)
    if role == 'user' and not user_msg:
        c = content
        is_tool_result_only = (
            isinstance(c, list) and
            len(c) > 0 and
            all(b.get('type') == 'tool_result' for b in c if isinstance(b, dict))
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
    conversation = '\\n\\n'.join(parts)
    # CONVERSATION<TAB>session_id 출력
    print(f'{conversation}\\t{session_id}')
" "$TRANSCRIPT_PATH" 2>/dev/null)

# 출력에서 CONVERSATION과 session_id 분리
CONVERSATION="${OUTPUT%$'\t'*}"
TRANSCRIPT_SESSION_ID="${OUTPUT##*$'\t'}"

# 빈 conversation이면 종료
if [[ -z "$CONVERSATION" || "$CONVERSATION" == "$OUTPUT" ]]; then
  echo '{}'
  exit 0
fi

# source_uri: stdin session_id 우선, 없으면 transcript에서 캡처한 것
SOURCE_URI="${SESSION_ID:-$TRANSCRIPT_SESSION_ID}"

# create_chunk로 저장 (3-tier pipeline: pending → queued → processed)
"$MCP_CLIENT" tools/call "{\"name\":\"create_chunk\",\"arguments\":{\"content\":$(echo "$CONVERSATION" | python3 -c 'import sys,json; print(json.dumps(sys.stdin.read().strip()))'),\"source\":\"$GROUP_ID\",\"group_id\":\"$GROUP_ID\",\"source_uri\":\"$SOURCE_URI\"}}" >/dev/null 2>&1

# 정상 종료 허용
echo '{}'
