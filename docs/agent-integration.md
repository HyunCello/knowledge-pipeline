# 외부 에이전트 통합

hyuncello_kg를 Hermes 외부의 AI 에이전트에 통합하는 방법.

## 통합 3단계

```
Layer 1: MCP 도구 (capability)     — "쓸 수는 있지만 안 씀"
Layer 2: 시스템 프롬프트 (hint)     — "쓰라고 했지만 안 들을 수 있음"
Layer 3: 라이프사이클 훅 (behavior) — "자동으로 읽고 쓰게 만듦" ← 핵심
```

## Layer 1: MCP 도구

`kg-mcp.hyuncello.com` (HTTP) 또는 `hyuncello-kg mcp --transport stdio` (로컬).

8개 도구: `get_context`, `search`, `get_node`, `hop`, `stats`, `create_node`, `create_edge`, `add_observation`

설정 가이드: [docs/mcp-client-setup.md](mcp-client-setup.md)

## Layer 2: 시스템 프롬프트

각 클라이언트의 시스템 프롬프트에 KG 사용 가이드 추가.

가이드: [docs/mcp-system-prompt.md](mcp-system-prompt.md)

## Layer 3: 라이프사이클 훅

Hermes의 `provider.py`가 하는 prefetch + sync_turn을 다른 에이전트의 라이프사이클 훅에 끼워넣기.

### OpenCode 플러그인

| Hermes (provider.py) | OpenCode (plugin) | 동작 |
|---------------------|-------------------|------|
| `on_turn_start` → `prefetch(query)` | `chat.message` 훅 → `get_context` MCP | 읽기 |
| `system_prompt_block()` | `experimental.chat.system.transform` | 주입 |
| `on_turn_end` → `sync_turn(user, assistant)` | `event` (message.updated) → `create_node` MCP | 쓰기 |

플러그인 위치: `~/.config/opencode/plugins/hyuncello-kg/`

### 다른 에이전트 확장

같은 패턴으로 다른 에이전트에도 적용 가능:

| 에이전트 | 훅 구조 | 상태 |
|----------|---------|------|
| Hermes | `provider.py` (on_turn_start/end) | ✅ 운영 중 |
| OpenCode | plugin (`chat.message`, `event`, `system.transform`) | ✅ 구현 완료 |
| Claude Desktop | MCP config + system prompt | ⏳ Layer 1-2만 |
| Cursor | MCP config + system prompt | ⏳ Layer 1-2만 |
| LangChain | Memory 클래스 어댑터 | 미구현 |
| 커스텀 에이전트 | Python SDK (`kg.prefetch()`, `kg.sync_turn()`) | 미구현 |
