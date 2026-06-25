# MCP 클라이언트 설정 가이드

hyuncello_kg MCP 서버를 Claude Desktop, Cursor, VS Code 등 외부 AI 에이전트에 연결하는 가이드.

## 엔드포인트

| Transport | 주소 | 용도 |
|-----------|------|------|
| HTTP (외부) | `https://kg-mcp.hyuncello.com/mcp` | 원격 에이전트 (Claude Desktop, Cursor 등) |
| HTTP (로컬) | `http://localhost:9100/mcp` | 같은 머신의 에이전트 |
| stdio | `hyuncello-kg mcp` | 로컬 subprocess (Claude Desktop 등) |

## 도구 목록 (8개)

| 도구 | 파라미터 | 설명 |
|------|----------|------|
| `get_context` | `query`, `top_k=5`, `group_id="default"`, `format="default"` | 검색 + 1-hop 그래프 확장. **대화 시작 시 항상 호출**. `format`: default\|compact\|json\|detailed |
| `search` | `query`, `top_k=10`, `mode=all`, `depth=1`, `rerank=false`, `group_id="default"`, `include_historical=false` | 3-way RRF 검색 (graph + vector + keyword). temporal 필터 (현재 유효한 엣지만) |
| `get_node` | `node_id`, `group_id="default"` | 노드 상세 조회 (UUID 또는 description) |
| `hop` | `node_id`, `depth=1`, `top_k=10`, `group_id="default"`, `include_historical=false` | 그래프 순회 (1-hop 또는 2-hop). temporal 필터 |
| `create_node` | `name`, `type=concept`, `source=mcp`, `group_id="default"` | 새 엔티티 생성 (group_id로 네임스페이스 지정) |
| `create_edge` | `source_name`, `target_name`, `relation`, `description?`, `source=mcp`, `group_id="default"` | 관계 생성 (source/target 노드를 group_id로 필터) |
| `add_observation` | `node_name`, `observation`, `group_id="default"` | 기존 노드에 관찰 추가 (대상 노드를 group_id로 필터) |
| `stats` | — | 지식 그래프 통계 |

### group_id 네임스페이스

여러 AI 에이전트가 같은 Neo4j를 공유하되, 각 에이전트는 자신의 `group_id`로 필터링된 지식만 조회/수정합니다.

- **기본값**: `"default"` (지정하지 않으면 기본 그룹)
- **용도**: 에이전트별 그래프 분리. 예: `group_id="agent-claude"`로 create_node → `group_id="default"`로 search 시 안 보임
- **적용 범위**: 모든 읽기/쓰기 도구 (stats 제외)
- **DuckDB fallback**: group_id 필드만 있고 사용하지 않음 (공유 지식)

### Temporal 기능 (시간적 유효성)

엣지의 시간적 유효성을 추적. 팩트 변경 시 이전 엣지의 `valid_to`를 설정하고 새 엣지 생성.

- **기본 동작**: `include_historical=false` (현재 유효한 팩트만)
- **과거 포함**: `include_historical=true` 시 과거 무효화된 엣지도 포함
- **적용 도구**: `search`, `hop`

### Context Templates (get_context 포맷)

`get_context` 도구의 `format` 파라미터로 출력 포맷 제어:

| 포맷 | 설명 |
|------|------|
| `default` | `## Knowledge Graph Context` + `### Search Results` + `### Related Entities` (기본) |
| `compact` | 한 줄 요약. 각 결과를 한 줄로. 엔티티만 |
| `json` | JSON 구조. 프로그래밍 접근용. `{"query":"...","results":[...],"related":[...]}` |
| `detailed` | 전체 내용. truncate 없음. 1-hop 관계 전체 |

---

## Claude Desktop

### HTTP transport (원격)

`~/Library/Application Support/Claude/claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "hyuncello-kg": {
      "url": "https://kg-mcp.hyuncello.com/mcp"
    }
  }
}
```

### stdio transport (로컬)

```json
{
  "mcpServers": {
    "hyuncello-kg": {
      "command": "/Users/yuhyun/.hermes/plugins/hyuncello_kg/bin/hyuncello-kg",
      "args": ["mcp", "--transport", "stdio"]
    }
  }
}
```

stdio 사용 시 환경변수가 필요하므로 `env` 섹션 추가:

```json
{
  "mcpServers": {
    "hyuncello-kg": {
      "command": "/Users/yuhyun/.hermes/plugins/hyuncello_kg/bin/hyuncello-kg",
      "args": ["mcp", "--transport", "stdio"],
      "env": {
        "NEO4J_PASSWORD": "<비밀번호>",
        "AROBOT_API_KEY": "<API 키>"
      }
    }
  }
}
```

> **권장**: HTTP transport 사용. launchd 서비스가 환경변수를 이미 관리하므로 클라이언트에서 비밀번호를 설정할 필요 없음.

---

## Cursor

`~/.cursor/mcp.json` (또는 Settings → MCP):

### HTTP transport (원격)

```json
{
  "mcpServers": {
    "hyuncello-kg": {
      "url": "https://kg-mcp.hyuncello.com/mcp"
    }
  }
}
```

### stdio transport (로컬)

```json
{
  "mcpServers": {
    "hyuncello-kg": {
      "command": "/Users/yuhyun/.hermes/plugins/hyuncello_kg/bin/hyuncello-kg",
      "args": ["mcp", "--transport", "stdio"]
    }
  }
}
```

---

## VS Code (Copilot)

`.vscode/mcp.json` (워크스페이스) 또는 `~/.vscode/mcp.json` (전역):

### HTTP transport (원격)

```json
{
  "servers": {
    "hyuncello-kg": {
      "url": "https://kg-mcp.hyuncello.com/mcp",
      "type": "http"
    }
  }
}
```

### stdio transport (로컬)

```json
{
  "servers": {
    "hyuncello-kg": {
      "command": "/Users/yuhyun/.hermes/plugins/hyuncello_kg/bin/hyuncello-kg",
      "args": ["mcp", "--transport", "stdio"],
      "type": "stdio"
    }
  }
}
```

---

## 시스템 프롬프트

각 클라이언트의 시스템 프롬프트에 다음 내용을 추가하면 지식 그래프 활용도가 크게 올라갑니다:

```
You have access to a shared knowledge graph via MCP tools. 

At the START of every conversation, call `get_context` with the user's query to retrieve relevant background knowledge.

When the user mentions entities, people, projects, or concepts, use `get_node` and `hop` to explore related knowledge.

When you discover new information that should be persisted, use `create_node`, `create_edge`, or `add_observation` to save it to the knowledge graph for future conversations.

Use `stats` to check the overall knowledge graph size when needed.
```

상세 가이드: [docs/mcp-system-prompt.md](mcp-system-prompt.md)

---

## 문제 해결

| 증상 | 원인 | 해결 |
|------|------|------|
| `initialize` 응답 없음 | 서버 미실행 | `launchctl list \| grep kg-mcp` 확인 |
| `neo4j password not set` | 환경변수 누락 | launchd plist 또는 .env 확인 |
| 연결은 되지만 search 실패 | Neo4j 컨테이너 다운 | `docker ps \| grep neo4j` 확인 |
| stdio 모드에서 환경변수 에러 | 클라이언트가 env 전달 안 함 | HTTP transport 사용 권장 |

### 서버 상태 확인

```bash
# launchd 서비스 상태
launchctl list | grep kg-mcp

# HTTP 핸드셰이크 테스트
curl -s -X POST https://kg-mcp.hyuncello.com/mcp \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}'

# Neo4j 컨테이너
docker ps | grep neo4j
```
