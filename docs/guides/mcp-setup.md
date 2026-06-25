# MCP 연결 가이드

## 로컬 (stdio)

### Claude Desktop

`~/Library/Application Support/Claude/claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "hyuncello-kg": {
      "command": "/Users/yuhyun/.hermes/plugins/hyuncello_kg/bin/hyuncello-kg",
      "args": ["mcp"]
    }
  }
}
```

### Cursor / VS Code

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

## 원격 (HTTP)

### 서버 시작

```bash
hyuncello-kg mcp --transport http --addr :9100
```

### 외부 노출

cloudflared 터널: `kg-mcp.hyuncello.com` → `localhost:9100`

### 클라이언트 설정

```json
{
  "mcpServers": {
    "hyuncello-kg": {
      "url": "https://kg-mcp.hyuncello.com/mcp"
    }
  }
}
```

## 도구

| 도구 | 설명 |
|------|------|
| `get_context` | 검색 + 1-hop 확장 (대화 시작 시 호출) |
| `search` | 3-way RRF 검색 |
| `get_node` | 노드 상세 조회 |
| `hop` | 그래프 순회 |
| `create_node` | 엔티티 생성 |
| `create_edge` | 관계 생성 |
| `add_observation` | 관찰 추가 |
| `stats` | KG 통계 |

상세 스펙은 [../integration/mcp.md](../integration/mcp.md) 참고.
