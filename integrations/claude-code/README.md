# Claude Code Integration

Hermes의 `provider.py` prefetch + sync_turn 패턴을 Claude Code command hooks로 구현.

## 작동 방식

```
사용자 프롬프트 제출 → UserPromptSubmit hook → get_context MCP 호출 → additionalContext 반환
                                                                    ↓
어시스턴트 응답 완료 → Stop hook → transcript 읽기 → create_node MCP 호출 → KG에 대화 저장
```

Claude Code는 hook 스크립트에 JSON을 stdin으로 주고, stdout으로 JSON을 받음.
`additionalContext` 필드를 통해 system prompt에 KG 컨텍스트를 주입.

## 설치

### 1. hooks 설정

`~/.claude/settings.json`:

```json
{
  "hooks": {
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "bash ~/.hermes/plugins/hyuncello_kg/integrations/shared/prefetch.sh"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "bash ~/.hermes/plugins/hyuncello_kg/integrations/shared/sync-turn.sh"
          }
        ]
      }
    ]
  }
}
```

### 2. 환경 변수 (선택)

| 변수 | 기본값 | 설명 |
|------|--------|------|
| `HYKG_MCP_URL` | `http://127.0.0.1:9100/mcp` | MCP 서버 URL |
| `HYKG_GROUP_ID` | `claude-code` | KG 네임스페이스 |
| `HYKG_TOP_K` | `5` | 검색 결과 수 |

## 훅 매핑

| Claude Code Hook | Hermes 대응 | 동작 |
|------------------|-------------|------|
| `UserPromptSubmit` | `on_turn_start` → `prefetch()` | 프롬프트 제출 시 KG 검색 → `additionalContext` 주입 |
| `Stop` | `on_turn_end` → `sync_turn()` | 응답 완료 시 transcript에서 대화 추출 → KG 저장 |

## stdin/stdout 포맷

### UserPromptSubmit

**stdin:**
```json
{
  "hook_event_name": "UserPromptSubmit",
  "prompt": "사용자가 입력한 텍스트",
  "session_id": "...",
  "transcript_path": "..."
}
```

**stdout (additionalContext):**
```json
{
  "hookSpecificOutput": {
    "hookEventName": "UserPromptSubmit",
    "additionalContext": "[Knowledge Graph Context]\n..."
  }
}
```

### Stop

**stdin:**
```json
{
  "hook_event_name": "Stop",
  "transcript_path": "~/.claude/sessions/.../transcript.jsonl"
}
```

**stdout:**
```json
{}
```

(빈 JSON = 정상 종료 허용)

## 주의사항

- `settings.json`에 기존 hooks가 있으면 병합해야 함 (OMX 등 다른 플러그인과 충돌 주의)
- `HYKG_GROUP_ID`를 `claude-code`로 설정하면 OpenCode/Codex와 그래프가 분리됨
- transcript 파일은 JSONL 포맷 — 마지막 user+assistant 메시지를 추출하여 저장
