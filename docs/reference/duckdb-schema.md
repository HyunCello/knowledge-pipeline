# DuckDB 스키마 (fallback)

`config.yaml`에 `neo4j.uri`가 설정되지 않으면 DuckDB를 사용한다 (fallback).
`internal/store/duckdb_graph.go`의 `ensureSchema()` 기준.

> **주의**: DuckDB는 fulltext 인덱스가 없으므로 keyword/graph search 시 Go BM25 fallback을 사용한다 (Score=0일 때). Neo4j가 primary이며, DuckDB는 Neo4j 장애 시 또는 로컬 개발용으로 사용한다.

## nodes 테이블

| 컬럼 | 타입 | 기본값 | 설명 |
|------|------|--------|------|
| id | VARCHAR | — | PK (UUID 또는 엔티티명) |
| type | VARCHAR | '' | person / organization / technology / concept / ... |
| description | VARCHAR | '' | 엔티티 이름/표현 |
| source | VARCHAR | '' | 출처 (slack/linear/notion/hermes/llm) |
| category | VARCHAR | '' | 분류 |
| confidence | FLOAT | 0.0 | 신뢰도 |
| rank | VARCHAR | '' | 랭크 |
| created_by | VARCHAR | '' | 생성자 |
| source_uri | VARCHAR | '' | 원본 URI |
| valid_from | VARCHAR | '' | 유효 시작 |
| valid_to | VARCHAR | '' | 유효 종료 |
| provenance | VARCHAR | '' | 출처 정보 (JSON 문자열) |
| aliases | VARCHAR | '[]' | 별칭 목록 (JSON 배열 문자열) |
| merge_count | INTEGER | 0 | 병합 횟수 |

## edges 테이블

| 컬럼 | 타입 | 기본값 | 설명 |
|------|------|--------|------|
| id | VARCHAR | — | PK (UUID 또는 `source\|relation\|target`) |
| source_id | VARCHAR | '' | 출발 노드 ID |
| target_id | VARCHAR | '' | 도착 노드 ID |
| relation | VARCHAR | '' | 관계 유형 |
| description | VARCHAR | '' | 관계 설명 |
| weight | FLOAT | 0.0 | 가중치 |
| source | VARCHAR | '' | 출처 |
| category | VARCHAR | '' | 분류 |
| confidence | FLOAT | 0.0 | 신뢰도 |
| rank | VARCHAR | '' | 랭크 |
| created_by | VARCHAR | '' | 생성자 |
| source_uri | VARCHAR | '' | 원본 URI |
| valid_from | VARCHAR | '' | 유효 시작 |
| valid_to | VARCHAR | '' | 유효 종료 |
| provenance | VARCHAR | '' | 출처 정보 (JSON 문자열) |
| conflict_resolution | VARCHAR | '' | 충돌 해결 전략 |
| competing | VARCHAR | '' | 경합 정보 (JSON 문자열) |

## vdb 테이블

| 컬럼 | 타입 | 기본값 | 설명 |
|------|------|--------|------|
| chunk_id | VARCHAR | — | PK |
| source_node_id | VARCHAR | '' | 소스 노드 ID |
| source | VARCHAR | '' | 출처 |
| source_uri | VARCHAR | '' | 원본 URI |
| content | VARCHAR | '' | 청크 텍스트 |
| embedding | FLOAT[1024] | — | 임베딩 벡터 (KURE-v1) |
| created_at | TIMESTAMP | CURRENT_TIMESTAMP | 생성 시각 |
| doc_id | VARCHAR | '' | 문서 ID |
| chunk_index | INTEGER | 0 | 청크 인덱스 |
| content_hash | VARCHAR | '' | 콘텐츠 해시 (incremental indexing) |
| seen_token | VARCHAR | '' | 활성 청크 마킹 |

## communities 테이블

| 컬럼 | 타입 | 설명 |
|------|------|------|
| id | INTEGER | PK |
| level | INTEGER | 계층 레벨 |
| parent_id | INTEGER | 부모 커뮤니티 ID |
| node_count | INTEGER | 멤버 노드 수 |
| edge_count | INTEGER | 내부 엣지 수 |
| modularity | FLOAT | Modularity Q 값 |
| created_at | TIMESTAMP | 생성 시각 |

## community_members 테이블

| 컬럼 | 타입 | 설명 |
|------|------|------|
| community_id | INTEGER | 커뮤니티 ID |
| node_id | VARCHAR | 멤버 노드 ID |

## community_reports 테이블

| 컬럼 | 타입 | 설명 |
|------|------|------|
| community_id | INTEGER | 커뮤니티 ID |
| title | VARCHAR | 리포트 제목 (LLM 생성) |
| summary | VARCHAR | 리포트 요약 (LLM 생성) |
| key_entities | VARCHAR | 핵심 엔티티 (JSON 문자열) |
| created_at | TIMESTAMP | 생성 시각 |

## ingest_state 테이블

| 컬럼 | 타입 | 설명 |
|------|------|------|
| source | VARCHAR | 소스 (slack/linear/notion/...) |
| resource_id | VARCHAR | 리소스 ID |
| watermark | VARCHAR | 워터마크 (마지막 처리 시각 등) |
| updated_at | BIGINT | 갱신 시각 (Unix timestamp) |

## 인덱스

현재 `CREATE INDEX` 없음. DuckDB는 fulltext 인덱스를 지원하지 않으므로 keyword/graph search 시 Go BM25 fallback을 사용한다.

- TODO: nodes.description, edges.source_id/target_id 인덱스 추가 (쿼리 성능 개선)

## upsert 패턴

go-duckdb 바인딩 버그 회피를 위해 `INSERT OR REPLACE` 기반 upsert 사용.
실패 시 최대 3회 재시도 (지수 백오프).

## DuckDB → Neo4j 마이그레이션

`migrate` 명령어로 DuckDB 데이터를 Neo4j로 이관:
- API 호출 0회 (임베딩 직접 복사)
- ~30초 소요
- `--batch-size` (기본 500), `--dry-run` 지원
- nodes, edges, vdb, ingest_state 전부 이관
