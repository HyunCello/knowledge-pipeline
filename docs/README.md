# hyuncello_kg 문서

## 구조

| 문서 | 설명 |
|------|------|
| [architecture.md](architecture.md) | 전체 아키텍처, 패키지 구조, 데이터 흐름, 쿼리 파이프라인 |
| [entity-resolution.md](entity-resolution.md) | Entity Resolution 4-tier 설계 + 구현 + 검증 결과 |
| [ingest-performance.md](ingest-performance.md) | Ingest 성능 경험 (9시간→30분), 비용 분석, 병목 해결 |
| [mcp-integration.md](mcp-integration.md) | MCP 서버 설정, 클라이언트 연결, 도구 목록 |
| [roadmap.md](roadmap.md) | 완료 요약 + TODO (단기/중기/장기) |

## Reference

| 문서 | 설명 |
|------|------|
| [reference/neo4j-schema.md](reference/neo4j-schema.md) | Neo4j 스키마 (제약조건, 인덱스, 라벨) |
| [reference/duckdb-schema.md](reference/duckdb-schema.md) | DuckDB 스키마 (fallback) |
| [reference/patterns.md](reference/patterns.md) | 설계 패턴 (IngestPipeline, ResolveNodeID 등) |

## Archive

과거 문서는 [archive/](archive/)에 보관. 현재 아키텍처와 다를 수 있음.

## Tasks

작업 관리는 [tasks/](tasks/)에 별도 관리.
