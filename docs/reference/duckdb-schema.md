# DuckDB 스키마

`internal/store/duckdb_graph.go`의 `ensureSchema()` 기준.

## nodes 테이블

| 컬럼 | 타입 | 기본값 | 설명 |
|------|------|--------|------|
| id | VARCHAR | — | PK (UUID) |
| type | VARCHAR | '' | person / organization / technology / concept / ... |
| description | VARCHAR | '' | 엔티티 이름/표현 |
| source | VARCHAR | '' | 출처 (slack/linear/notion/hermes/mecab/kiwi/gliner) |
| category | VARCHAR | '' | 분류 |
| confidence | FLOAT | 0.0 | 신뢰도 |
| rank | INTEGER | 0 | 랭크 |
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
| id | VARCHAR | — | PK (UUID) |
| source_id | VARCHAR | '' | 출발 노드 ID |
| target_id | VARCHAR | '' | 도착 노드 ID |
| relation | VARCHAR | '' | 관계 유형 |
| description | VARCHAR | '' | 관계 설명 |
| weight | FLOAT | 0.0 | 가중치 |
| source | VARCHAR | '' | 출처 |
| category | VARCHAR | '' | 분류 |
| confidence | FLOAT | 0.0 | 신뢰도 |
| rank | INTEGER | 0 | 랭크 |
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

## 인덱스

현재 `CREATE INDEX` 없음. TODO: nodes.description, edges.source_id/target_id 인덱스 추가.
