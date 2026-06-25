# hyuncello_kg 문서

## 구조

```
docs/
├── getting-started.md   # 5분 시작 가이드 (tutorial)
├── guides/              # How-to (특정 작업 수행)
├── architecture/        # Explanation (왜 이렇게 설계했나)
├── ingest/              # 도메인 지식 (ER, 성능)
├── integration/         # 외부 연동 (MCP)
├── reference/           # Reference (사실 조회)
├── roadmap.md           # TODO
├── archive/             # 과거 문서
└── tasks/               # 작업 관리
```

[Diátaxis](https://diataxis.fr/) 프레임워크 기반 — tutorial / how-to / reference / explanation 4분류.

## 문서

### Tutorial

| 문서 | 설명 |
|------|------|
| [getting-started.md](getting-started.md) | 설치, 설정, 첫 쿼리 |

### How-to (Guides)

| 문서 | 설명 |
|------|------|
| [guides/ingest.md](guides/ingest.md) | Slack/Linear/Notion/RSS ingest |
| [guides/query.md](guides/query.md) | 검색, 순회, 커뮤니티 |
| [guides/mcp-setup.md](guides/mcp-setup.md) | MCP 서버 연결 |

### Explanation (Architecture)

| 문서 | 설명 |
|------|------|
| [architecture/overview.md](architecture/overview.md) | 전체 구조, 패키지, 데이터 흐름 |
| [architecture/patterns.md](architecture/patterns.md) | 설계 패턴 |

### Domain (Ingest)

| 문서 | 설명 |
|------|------|
| [ingest/entity-resolution.md](ingest/entity-resolution.md) | Entity Resolution 4-tier 설계 + 구현 |
| [ingest/performance.md](ingest/performance.md) | 성능 (9시간→30분), 비용 분석 |

### Integration

| 문서 | 설명 |
|------|------|
| [integration/mcp.md](integration/mcp.md) | MCP 서버 스펙, 도구, 설정 |

### Reference

| 문서 | 설명 |
|------|------|
| [reference/cli.md](reference/cli.md) | CLI 명령어 전체 목록 |
| [reference/neo4j-schema.md](reference/neo4j-schema.md) | Neo4j 스키마 |
| [reference/duckdb-schema.md](reference/duckdb-schema.md) | DuckDB 스키마 (fallback) |

### Planning

| 문서 | 설명 |
|------|------|
| [roadmap.md](roadmap.md) | 완료 요약 + TODO |
