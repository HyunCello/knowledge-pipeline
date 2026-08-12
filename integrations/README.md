# Agent Integrations

hyuncello-kg를 다른 AI 에이전트에 통합하는 라이프사이클 훅 모음.

Hermes는 `provider.py`의 `on_turn_start` → `prefetch()` / `on_turn_end` → `sync_turn()`으로
매 턴 자동으로 KG를 읽고 쓴다. 다른 에이전트에는 이 미들웨어가 없다.

이 디렉토리는 **각 에이전트의 확장 메커니즘에 맞춰 동일한 패턴을 끼워넣는** 통합 패키지다.

## 빠른 시작

```bash
# 전체 설치 (4개 에이전트 전부)
./install.sh all

# 개별 설치
./install.sh claude-code
./install.sh codex
./install.sh opencode
./install.sh kimi-code

# 제거
./uninstall.sh all
./uninstall.sh claude-code
```

## 구조

```
integrations/
├── install.sh              # 자동 설치 스크립트
├── uninstall.sh            # 자동 제거 스크립트
├── shared/                 # 공통 스크립트 (Claude Code / Codex 공유)
│   ├── mcp-client.sh       #   MCP HTTP 클라이언트 (curl 기반)
│   ├── prefetch.sh         #   UserPromptSubmit → get_context 호출
│   └── sync-turn.sh        #   Stop → create_node 호출
├── opencode/               # OpenCode (TypeScript 플러그인, in-process)
│   ├── src/index.ts        #   플러그인 소스
│   ├── package.json
│   ├── tsconfig.json
│   └── README.md
├── claude-code/            # Claude Code (command hooks)
│   ├── settings.example.json
│   └── README.md
├── codex/                  # Codex CLI (command hooks, OMX 병합)
│   ├── hooks.example.json
│   └── README.md
├── kimi-code/              # Kimi Code CLI (MCP 서버 + Stop hook)
│   ├── config.example.toml
│   └── README.md
└── README.md              # 이 파일
```

## 지원 에이전트

| 에이전트 | 확장 방식 | prefetch 훅 | sync_turn 훅 | group_id |
|----------|-----------|-------------|-------------|----------|
| **Hermes** | Python provider.py (내장) | `on_turn_start` | `on_turn_end` | `default` |
| **OpenCode** | TypeScript 플러그인 | `chat.message` | `event` (completed) | `opencode` |
| **Claude Code** | Command hooks (bash) | `UserPromptSubmit` | `Stop` | `claude-code` |
| **Codex** | Command hooks (bash) | `UserPromptSubmit` | `Stop` | `codex` |
| **Kimi Code** | MCP 서버 + Stop hook (TOML) | MCP 도구 자동 호출 | `Stop` | `kimi-code` |

## install.sh 동작

1. **MCP 헬스체크** — `kg-mcp.hyuncello.com` 응답 확인
2. **기존 설정 백업** — `*.hykg-backup` 파일 생성
3. **JSON 병합** — 기존 hooks 보존, hyuncello-kg 훅 추가 (idempotent)
4. **검증** — UserPromptSubmit + Stop 훅 존재 확인

### 에이전트별 설치 상세

| 에이전트 | 설정 파일 | 설치 방식 |
|----------|-----------|-----------|
| Claude Code | `~/.claude/settings.json` | JSON 병합 |
| Codex | `~/.codex/hooks.json` | JSON 병합 (OMX 보존) |
| OpenCode | `~/.config/opencode/plugins/hyuncello-kg/` | 플러그인 복사 + 빌드 + `opencode.json` 등록 |
| Kimi Code | `~/.kimi/config.toml` + `kimi mcp add` | MCP 서버 등록 + Stop hook TOML 병합 |

## 핵심 원칙

1. **가로채기 없음** — OpenAI API 프록시 같은 중간 가로채기 방식 사용 안 함
2. **라이프사이클 훅** — 각 에이전트의 공식 확장 메커니즘에 끼워넣기
3. **투명성** — 에이전트는 KG를 쓰고 있다는 걸 모름, 자동으로 작동
4. **네임스페이스 분리** — `group_id`로 에이전트별 그래프 분리 (선택적 공유 가능)
5. **공통 MCP** — 모든 에이전트가 동일한 MCP 서버 사용
6. **Idempotent** — install.sh 여러 번 실행해도 안전 (중복 추가 안 됨)

## 환경 변수

| 변수 | 기본값 | 설명 |
|------|--------|------|
| `HYKG_MCP_URL` | `http://127.0.0.1:9100/mcp` | MCP 서버 URL |
| `HYKG_GROUP_ID` | 에이전트별 상이 | KG 네임스페이스 |
| `HYKG_TOP_K` | `5` | prefetch 검색 결과 수 |

## 데이터 흐름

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

## 새 에이전트 추가

1. `integrations/<agent-name>/` 디렉토리 생성
2. 해당 에이전트의 확장 메커니즘 조사 (hooks, plugins, middleware)
3. `shared/mcp-client.sh` 또는 직접 MCP HTTP 호출로 prefetch/sync_turn 구현
4. `README.md` + 설정 예제 파일 작성
5. `install.sh` / `uninstall.sh`에 설치/제거 로직 추가
6. 이 README.md의 표에 추가
