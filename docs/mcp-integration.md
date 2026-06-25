# MCP 통합

hyuncello_kg MCP 서버를 외부 AI 에이전트에 연결하는 방법.

## 엔드포인트

| Transport | 명령어 | 엔드포인트 | 용도 |
|-----------|--------|-----------|------|
| stdio | `hyuncello-kg mcp` | stdin/stdout | 로컬 에이전트 직접 연결 |
| HTTP (Streamable HTTP) | `hyuncello-kg mcp --transport http --addr :9100` | `http://localhost:9100/mcp` | 원격/외부 에이전트 연결 |

- **프로토콜**: MCP 2025-03-26 Streamable HTTP
- **외부 노출**: `kg-mcp.hyuncello.com` → `localhost:9100` (cloudflared 터널)
- **인증**: 현재 없음 (CF Access 또는 API key 추가 가능)

## 도구 (8개)

| 도구 | 파라미터 | 비고 |
|------|----------|------|
| `get_context` | `query`, `top_k=5`, `group_id="default"`, `format="default"` | 검색 + 1-hop 확장. format: default\|compact\|json\|detailed |
| `search` | `query`, `top_k=10`, `mode=all`, `depth=1`, `rerank=false`, `group_id`, `include_historical=false` | 3-way RRF. temporal 필터 |
| `get_node` | `node_id`, `group_id` | 노드 상세 조회 |
| `hop` | `node_id`, `depth=1`, `top_k=10`, `group_id`, `include_historical=false` | 그래프 순회 |
| `create_node` | `name`, `type=concept`, `source=mcp`, `group_id` | 엔티티 생성 |
| `create_edge` | `source_name`, `target_name`, `relation`, `description?`, `source=mcp`, `group_id` | 관계 생성 |
| `add_observation` | `node_name`, `observation`, `group_id` | 관찰 추가 |
| `stats` | — | 통계 |

- **group_id**: 에이전트별 그래프 네임스페이스. `withGroupID()` 헬퍼로 일시적 설정 + defer 복원
- **temporal**: `include_historical` 파라미터 (기본 false = 현재 유효한 엣지만)
- **context templates**: `get_context`에 `format` 파라미터 (default/compact/json/detailed)

## 클라이언트 설정

### Claude Desktop

`~/Library/Application Support/Claude/claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "hyuncello-kg": {
      "command": "/path/to/hyuncello-kg",
      "args": ["mcp"]
    }
  }
}
```

### Cursor / VS Code (HTTP)

```json
{
  "mcpServers": {
    "hyuncello-kg": {
      "url": "https://kg-mcp.hyuncello.com/mcp"
    }
  }
}
```

### 로컬 HTTP

```bash
hyuncello-kg mcp --transport http --addr :9100
# → http://localhost:9100/mcp
```

## System Prompt 가이드

MCP 도구를 사용하는 에이전트에게 다음 안내를 시스템 프롬프트에 포함:

```
다음 지식 그래프 MCP 도구를 사용할 수 있습니다:

1. get_context(query) — 대화 시작 시 항상 먼저 호출. 검색 + 1-hop 그래프 확장.
2. search(query) — 3-way RRF 검색 (graph + vector + keyword).
3. get_node(node_id) — 특정 노드 상세 조회.
4. hop(node_id) — 그래프 순회 (1-hop/2-hop).
5. create_node(name, type) — 새 엔티티 생성.
6. create_edge(source, target, relation) — 관계 생성.
7. add_observation(node, observation) — 기존 노드에 관찰 추가.
8. stats() — KG 통계.

사용 순서:
- 대화 시작: get_context(query)로 관련 지식 검색
- 깊은 탐색: hop(node_id)로 이웃 노드 확장
- 새 지식: create_node/create_edge로 KG에 추가
```

## 외부 에이전트 통합 (3단계)

### 1단계: MCP 연결

에이전트가 MCP 프로토콜로 hyuncello-kg에 연결. stdio (로컬) 또는 HTTP (원격).

### 2단계: clientInfo 자동 식별

MCP `initialize` 요청의 `clientInfo`에서 에이전트 이름 자동 추출:
- `source = "mcp:{agentName}"` (예: `mcp:claude-desktop`)
- `source_uri = "mcp://{agentName}/conv/{id}"`

### 3단계: model 파라미터 수집

MCP 도구 호출 시 `model` 파라미터로 사용 모델 수집 → provenance에 기록.
