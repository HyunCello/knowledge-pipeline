# OpenCode Integration

Hermes의 `provider.py` prefetch + sync_turn 패턴을 OpenCode 플러그인으로 구현.

## 작동 방식

```
사용자 메시지 → chat.message 훅 → get_context MCP 호출 → system prompt에 주입
                                                                    ↓
어시스턴트 응답 완료 → event 훅 → create_node MCP 호출 → KG에 대화 저장
```

에이전트는 KG를 쓰고 있다는 걸 모름. 투명하게 작동.

## 설치

### 1. 빌드

```bash
cd integrations/opencode
npm install
npm run build
```

### 2. OpenCode config에 등록

`~/.config/opencode/opencode.json`:

```json
{
  "plugins": {
    "hyuncello-kg": {
      "path": "~/.hermes/plugins/hyuncello_kg/integrations/opencode/dist/index.js",
      "enabled": true
    }
  }
}
```

### 3. 환경 변수 (선택)

| 변수 | 기본값 | 설명 |
|------|--------|------|
| `HYKG_MCP_URL` | `http://127.0.0.1:9100/mcp` | MCP 서버 URL |
| `HYKG_GROUP_ID` | `opencode` | KG 네임스페이스 (에이전트별 분리) |

## 훅 매핑

| OpenCode Hook | Hermes 대응 | 동작 |
|---------------|-------------|------|
| `chat.message` | `on_turn_start` → `prefetch()` | 사용자 메시지 수신 시 KG 검색 |
| `experimental.chat.system.transform` | `system_prompt_block()` | 검색 결과를 system prompt에 주입 |
| `event` (message.updated, completed) | `on_turn_end` → `sync_turn()` | 응답 완료 시 대화를 KG에 저장 |
