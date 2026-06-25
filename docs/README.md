# hyuncello_kg 문서

## 구조

```
docs/
├── architecture/     # 아키텍처, 패키지 구조, 설계 패턴
├── ingest/           # Ingest 파이프라인, Entity Resolution, 성능
├── integration/      # MCP, 외부 에이전트 연동
├── reference/        # DB 스키마 (Neo4j, DuckDB)
├── roadmap.md        # TODO (단기/중기/장기)
├── archive/          # 과거 문서 (참고용)
└── tasks/            # 작업 관리
```

## 문서

### Architecture

| 문서 | 설명 |
|------|------|
| [architecture/overview.md](architecture/overview.md) | 전체 구조, 패키지, 데이터 흐름, 쿼리 파이프라인 |
| [architecture/patterns.md](architecture/patterns.md) | 설계 패턴 (IngestPipeline, ResolveNodeID 등) |

### Ingest

| 문서 | 설명 |
|------|------|
| [ingest/entity-resolution.md](ingest/entity-resolution.md) | Entity Resolution 4-tier 설계 + 구현 + 검증 |
| [ingest/performance.md](ingest/performance.md) | Ingest 성능 (9시간→30분), 비용 분석, 교훈 |

### Integration

| 문서 | 설명 |
|------|------|
| [integration/mcp.md](integration/mcp.md) | MCP 서버 설정, 클라이언트 연결, 도구 목록 |

### Reference

| 문서 | 설명 |
|------|------|
| [reference/neo4j-schema.md](reference/neo4j-schema.md) | Neo4j 스키마 (제약조건, 인덱스, 라벨) |
| [reference/duckdb-schema.md](reference/duckdb-schema.md) | DuckDB 스키마 (fallback) |

### Planning

| 문서 | 설명 |
|------|------|
| [roadmap.md](roadmap.md) | 완료 요약 + TODO |
