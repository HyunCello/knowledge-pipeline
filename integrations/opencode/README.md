# OpenCode 플러그인 — hyuncello-kg

Hermes의 `provider.py` prefetch + sync_turn 패턴을 OpenCode에 그대로 적용한 플러그인.

MCP 도구를 수동으로 호출할 필요 없이, OpenCode의 라이프사이클 훅으로 자동 읽기/쓰기.

## 아키텍처

```
[사용자 메시지]
    ↓
[OpenCode chat.message 훅]
    → get_context(query) MCP 호출
    → 결과를 pendingContext에 저장
    ↓
[OpenCode system.transform 훅]
    → pendingContext를 system prompt에 주입
    ↓
[LLM 호출] (KG 지식이 자동으로 컨텍스트에 포함됨)
    ↓
[LLM 응답 완료]
    ↓
[OpenCode event 훅 (message.updated, assistant, completed)]
    → session.messages()로 응답 텍스트 조회
    → sync_turn(userText, assistantText) → create_node MCP 호출
    → KG에 새 지식 저장
```

## Hermes와의 비교

| 동작 | Hermes (provider.py) | OpenCode (plugin) |
|------|---------------------|-------------------|
| 읽기 (prefetch) | `on_turn_start` → `prefetch(query)` | `chat.message` 훅 → `get_context` MCP 호출 |
| 주입 | `system_prompt_block()` | `experimental.chat.system.transform` 훅 |
| 쓰기 (sync) | `on_turn_end` → `sync_turn(user, assistant)` | `event` 훅 (message.updated) → `create_node` MCP 호출 |

## 설치

### 1. 플러그인 빌드

```bash
cd ~/.config/opencode/plugins/hyuncello-kg
npm install
npx esbuild src/index.ts --bundle --format=esm --platform=node --outfile=dist/index.js
```

### 2. OpenCode config에 등록

`~/.config/opencode/opencode.json`:

```json
{
  "plugin": [
    "oh-my-openagent@latest",
    "./plugins/hyuncello-kg"
  ]
}
```

### 3. 환경변수 (선택)

| 변수 | 기본값 | 설명 |
|------|--------|------|
| `HYKG_MCP_URL` | `http://127.0.0.1:9100/mcp` | MCP 서버 주소 |
| `HYKG_GROUP_ID` | `opencode` | 에이전트 네임스페이스 (group_id) |

## 파일 구조

```
~/.config/opencode/plugins/hyuncello-kg/
├── package.json
├── tsconfig.json
├── src/
│   └── index.ts          # 플러그인 소스
└── dist/
    └── index.js          # 빌드 결과 (esbuild)
```

## 훅 상세

### chat.message (읽기)

사용자 메시지 수신 시:
1. 메시지 텍스트 추출
2. `get_context` MCP 도구 호출 (group_id=opencode, format=default)
3. 결과를 `pendingContext`에 저장

### experimental.chat.system.transform (주입)

system prompt 구성 시:
1. `pendingContext`가 있으면 `output.system` 배열에 추가
2. 한 번 사용 후 초기화

### event → message.updated (쓰기)

어시스턴트 메시지 완료 시:
1. `event.type === "message.updated"` && `role === "assistant"` && `time.completed` 확인
2. `client.session.messages()`로 세션 메시지 조회
3. `messageID`로 해당 메시지의 parts 찾기
4. 텍스트 추출 후 `create_node` MCP 도구 호출 (type=conversation, source=opencode, group_id=opencode)

## 확장 가능성

- **alembic MCP 도구 추가**: 현재 sync_turn은 `create_node`로 대화를 통째로 저장. MCP에 `alembic` 도구를 추가하면 LLM으로 엔티티/관계 추출 후 구조화 저장 가능.
- **다른 에이전트 플러그인**: 같은 패턴으로 Claude Desktop, Cursor 등에도 라이프사이클 훅 플러그인 작성 가능.
- **Context Templates**: `get_context`의 `format` 파라미터로 OpenCode에 맞는 포맷 선택 가능 (compact, json 등).
