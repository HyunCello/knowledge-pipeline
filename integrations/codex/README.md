# Codex CLI Integration

Hermes의 `provider.py` prefetch + sync_turn 패턴을 Codex CLI command hooks로 구현.

Codex는 Claude Code와 동일한 hook 포맷을 사용하므로, `shared/` 스크립트를 그대로 공유.

## 작동 방식

```
사용자 프롬프트 제출 → UserPromptSubmit hook → get_context MCP 호출 → additionalContext 반환
                                                                    ↓
어시스턴트 응답 완료 → Stop hook → transcript 읽기 → create_node MCP 호출 → KG에 대화 저장
```

## 설치

### 1. hooks 설정

`~/.codex/hooks.json`:

```json
{
  "hooks": {
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "bash ~/.hermes/plugins/hyuncello_kg/integrations/shared/prefetch.sh",
            "statusMessage": "hyuncello-kg: prefetching from KG"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "bash ~/.hermes/plugins/hyuncello_kg/integrations/shared/sync-turn.sh",
            "statusMessage": "hyuncello-kg: syncing to KG"
          }
        ]
      }
    ]
  }
}
```

> **주의**: 기존 OMX hooks가 `~/.codex/hooks.json`에 있음. 병합이 필요함.
> 아래 "OMX와 병합" 섹션 참조.

### 2. 환경 변수 (선택)

| 변수 | 기본값 | 설명 |
|------|--------|------|
| `HYKG_MCP_URL` | `http://127.0.0.1:9100/mcp` | MCP 서버 URL |
| `HYKG_GROUP_ID` | `codex` | KG 네임스페이스 |
| `HYKG_TOP_K` | `5` | 검색 결과 수 |

## OMX와 병합

기존 `~/.codex/hooks.json`에 OMX hooks가 있음. 각 이벤트의 `hooks` 배열에 hyuncello-kg hook을 추가:

```json
{
  "hooks": {
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "node \"/usr/local/lib/node_modules/oh-my-codex/dist/scripts/codex-native-hook.js\"",
            "statusMessage": "Applying OMX prompt routing"
          },
          {
            "type": "command",
            "command": "bash ~/.hermes/plugins/hyuncello_kg/integrations/shared/prefetch.sh",
            "statusMessage": "hyuncello-kg: prefetching from KG"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "node \"/usr/local/lib/node_modules/oh-my-codex/dist/scripts/codex-native-hook.js\"",
            "timeout": 30
          },
          {
            "type": "command",
            "command": "bash ~/.hermes/plugins/hyuncello_kg/integrations/shared/sync-turn.sh",
            "statusMessage": "hyuncello-kg: syncing to KG"
          }
        ]
      }
    ]
  }
}
```

## 훅 매핑

| Codex Hook | Hermes 대응 | 동작 |
|------------|-------------|------|
| `UserPromptSubmit` | `on_turn_start` → `prefetch()` | 프롬프트 제출 시 KG 검색 → `additionalContext` 주입 |
| `Stop` | `on_turn_end` → `sync_turn()` | 응답 완료 시 transcript에서 대화 추출 → KG 저장 |

## Claude Code와의 차이

- **포맷**: 동일 (stdin JSON → stdout JSON)
- **스크립트**: 동일 (`shared/prefetch.sh`, `shared/sync-turn.sh` 공유)
- **설정 파일**: `~/.codex/hooks.json` vs `~/.claude/settings.json`
- **기본 group_id**: `codex` vs `claude-code` (그래프 분리)
- **OMX 병합**: Codex는 OMX hooks가 이미 있으므로 병합 필요
