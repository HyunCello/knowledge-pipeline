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

Hermes의 `provider.py`가 하는 prefetch + sync_turn을 다른 에이전트의 **공식 확장 메커니즘**에 끼워넣기.

**원칙**: 가로채기(프록시)가 아니라 라이프사이클 훅. 각 에이전트가 제공하는 확장 포인트에 정석적으로 삽입.

### 구현체

`integrations/` 디렉토리에 에이전트별 통합 패키지가 있다.

| 에이전트 | 확장 방식 | prefetch 훅 | sync_turn 훅 | group_id | 상태 |
|----------|-----------|-------------|-------------|----------|------|
| **Hermes** | Python provider.py (내장) | `on_turn_start` | `on_turn_end` | `default` | ✅ 운영 중 |
| **OpenCode** | TypeScript 플러그인 (in-process) | `chat.message` | `event` (completed) | `opencode` | ✅ 구현 완료 |
| **Claude Code** | Command hooks (bash, stdin→stdout JSON) | `UserPromptSubmit` | `Stop` | `claude-code` | ✅ 구현 완료 |
| **Codex** | Command hooks (bash, OMX 병합) | `UserPromptSubmit` | `Stop` | `codex` | ✅ 구현 완료 |

### 구조

```
integrations/
├── install.sh              # 자동 설치 스크립트
├── uninstall.sh            # 자동 제거 스크립트
├── shared/                 # 공통 스크립트 (Claude Code / Codex 공유)
│   ├── mcp-client.sh       #   MCP HTTP 클라이언트 (curl 기반)
│   ├── prefetch.sh         #   UserPromptSubmit hook → get_context 호출
│   └── sync-turn.sh        #   Stop hook → create_node 호출
├── opencode/               # OpenCode (TypeScript 플러그인)
│   ├── src/index.ts
│   ├── package.json
│   ├── tsconfig.json
│   └── README.md
├── claude-code/            # Claude Code (command hooks)
│   ├── settings.example.json
│   └── README.md
├── codex/                  # Codex CLI (command hooks, OMX 병합)
│   ├── hooks.example.json
│   └── README.md
└── README.md
```

### 훅 매핑

각 에이전트의 확장 포인트와 Hermes의 대응:

| Hermes (provider.py) | OpenCode (plugin) | Claude Code / Codex (hooks) | 동작 |
|----------------------|-------------------|------------------------------|------|
| `on_turn_start` → `prefetch(query)` | `chat.message` → `get_context` MCP | `UserPromptSubmit` → `get_context` MCP | 읽기: 대화 시작 시 KG 검색 |
| `system_prompt_block()` | `experimental.chat.system.transform` | `additionalContext` (stdout JSON) | 주입: 검색 결과를 system prompt에 추가 |
| `on_turn_end` → `sync_turn(user, assistant)` | `event` (completed) → `create_node` MCP | `Stop` → `create_node` MCP | 쓰기: 응답 완료 시 대화를 KG에 저장 |

### 설치

```bash
# 전체 설치 (3개 에이전트 전부)
cd integrations && ./install.sh all

# 개별 설치
./install.sh claude-code
./install.sh codex
./install.sh opencode

# 제거 (hyuncello-kg 훅만 선택 제거, OMX 등 기존 훅 보존)
./uninstall.sh all
```

install.sh 동작: MCP 헬스체크 → 기존 설정 백업 → JSON 병합(idempotent) → 검증

각 에이전트별 상세 가이드:
- **OpenCode**: [integrations/opencode/README.md](../integrations/opencode/README.md)
- **Claude Code**: [integrations/claude-code/README.md](../integrations/claude-code/README.md)
- **Codex**: [integrations/codex/README.md](../integrations/codex/README.md)
- **전체 가이드**: [integrations/README.md](../integrations/README.md)

### 환경 변수

| 변수 | 기본값 | 설명 |
|------|--------|------|
| `HYKG_MCP_URL` | `http://127.0.0.1:9100/mcp` | MCP 서버 URL |
| `HYKG_GROUP_ID` | 에이전트별 상이 | KG 네임스페이스 (에이전트별 그래프 분리) |
| `HYKG_TOP_K` | `5` | prefetch 검색 결과 수 |

### 데이터 흐름

```
                    ┌─────────────────────────────────────────────────┐
                    │              hyuncello-kg MCP                    │
                    │         (kg-mcp.hyuncello.com:9100)              │
                    │                                                  │
                    │  search · get_context · create_node · ...        │
                    └──────────────┬───────────────────────────────────┘
                                   │
                    ┌──────────────┼──────────────────────────┐
                    │              │                          │
            ┌───────▼──────┐  ┌───▼────────┐  ┌─────────────▼──────┐
            │   Hermes     │  │  OpenCode   │  │ Claude Code/Codex  │
            │ provider.py  │  │  plugin.ts  │  │  prefetch.sh       │
            │ (in-process) │  │ (in-process)│  │  sync-turn.sh      │
            └──────────────┘  └────────────┘  └────────────────────┘
```

### 새 에이전트 추가

1. `integrations/<agent-name>/` 디렉토리 생성
2. 해당 에이전트의 확장 메커니즘 조사 (hooks, plugins, middleware)
3. `shared/mcp-client.sh` 또는 직접 MCP HTTP 호출로 prefetch/sync_turn 구현
4. `README.md` + 설정 예제 파일 작성
5. `install.sh` / `uninstall.sh`에 설치/제거 로직 추가
6. 이 문서의 표에 추가
