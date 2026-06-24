# Neo4j 스키마

`internal/store/neo4j_graph.go`의 `ensureSchema()` 기준. Neo4j 5 (Docker, `neo4j-kg` 컨테이너, 포트 7474/7687, 로컬 폴더 bind mount).

## 제약조건 (Constraints)

| 이름 | 대상 | 속성 | 설명 |
|------|------|------|------|
| `entity_id` | `(e:Entity)` | `e.id` | UNIQUE |
| `chunk_id` | `(c:Chunk)` | `c.chunk_id` | UNIQUE |
| `community_id` | `(c:Community)` | `c.id` | UNIQUE |
| `ingest_state_key` | `(i:IngestState)` | `(i.source, i.resource_id)` | UNIQUE (node key) |

## 인덱스

| 이름 | 종류 | 대상 | 속성 | 설명 |
|------|------|------|------|------|
| `entity_fts` | FULLTEXT (Lucene) | `(e:Entity)` | `[e.id, e.description, e.type, e.aliases]` | BM25 score 반환 — graph/2-hop/community search |
| `chunk_fts` | FULLTEXT (Lucene) | `(c:Chunk)` | `[c.content]` | BM25 score 반환 — keyword search |
| `chunk_embedding` | VECTOR (HNSW) | `(c:Chunk)` | `c.embedding` | 1024dim, cosine similarity — vector search |

### Fulltext 쿼리 패턴

```cypher
// entity 검색 (graph/2-hop/community) — group_id 필터 포함
CALL db.index.fulltext.queryNodes('entity_fts', $query)
YIELD node, score
WITH node, score
WHERE node.group_id = $group_id
RETURN node.id AS id, node.description AS description, score
ORDER BY score DESC
LIMIT $limit

// chunk 검색 (keyword)
CALL db.index.fulltext.queryNodes('chunk_fts', $query)
YIELD node, score
RETURN node.chunk_id AS chunk_id, node.content AS content, score
ORDER BY score DESC
LIMIT $limit
```

- Lucene query: `"kw1 OR kw2 OR ..."` (키워드를 OR로 결합)
- score: native BM25 (7.2, 10.8 등 정확값) — 이전 Go BM25(0.xx 대) 대체
- **group_id 필터**: entity fulltext 결과 후 `WHERE node.group_id = $group_id`로 해당 에이전트 그룹의 노드만 필터링 (chunk_fts는 group_id 미적용 — VDB는 공유)

### Temporal 필터 패턴

엣지 순회 쿼리(Search1Hop/Search2Hop/GetNodeEdges/SearchNodesByKeywords2Hop)는 현재 유효한 엣지만 반환하는 temporal 필터를 포함한다:

```cypher
// 1-hop 순회 (group_id + temporal 필터)
MATCH (n:Entity {id: $nodeID, group_id: $group_id})-[r:RELATES_TO]-(m:Entity)
WHERE (r.valid_to IS NULL OR r.valid_to = '' OR r.valid_to > $now)
RETURN ...
LIMIT $limit

// 2-hop 순회 (두 홉 모두 temporal 필터)
MATCH (n1:Entity {id: $nodeID, group_id: $group_id})-[r1:RELATES_TO]-(mid:Entity)-[r2:RELATES_TO]-(n3:Entity)
WHERE n3.id <> $nodeID
  AND (r1.valid_to IS NULL OR r1.valid_to = '' OR r1.valid_to > $now)
  AND (r2.valid_to IS NULL OR r2.valid_to = '' OR r2.valid_to > $now)
RETURN ...
LIMIT $limit
```

- `$now`: `time.Now().UTC().Format(time.RFC3339)` (ISO 8601)
- `valid_to`가 NULL, 빈 문자열, 또는 미래 시간이면 현재 유효한 엣지로 간주

### Vector 검색 패턴

```cypher
CALL db.index.vector.queryNodes('chunk_embedding', $topK, $embedding)
YIELD node, score
RETURN node.chunk_id AS chunk_id, node.content AS content, score
```

- HNSW (Hierarchical Navigable Small World) 근사 최근접 이웃
- 1024차원, cosine similarity
- 임베딩 모델: KURE-v1 (passage/query prefix 적용)

## 노드 라벨

### `:Entity`

DuckDB `nodes` 테이블과 동일 스키마. `group_id` 속성이 추가되어 에이전트별 그래프 분리를 지원한다.

| 속성 | 타입 | 설명 |
|------|------|------|
| id | STRING | PK (UUID 또는 엔티티명) |
| type | STRING | person / organization / technology / concept / ... |
| description | STRING | 엔티티 이름/표현 |
| source | STRING | 출처 (slack / linear / notion / hermes / llm). `hermes` = sync_turn/alembic으로 추출된 Hermes 대화 엔티티 |
| category | STRING | 분류 |
| confidence | FLOAT | 신뢰도 |
| rank | STRING | 랭크 |
| created_by | STRING | 생성자 |
| source_uri | STRING | 원본 URI |
| valid_from | STRING | 유효 시작 |
| valid_to | STRING | 유효 종료 |
| provenance | STRING | 출처 정보 (JSON 문자열) |
| aliases | STRING | 별칭 목록 (JSON 배열 문자열) |
| merge_count | INTEGER | 병합 횟수 |
| group_id | STRING | 에이전트별 그래프 네임스페이스 (기본 `"default"`). Neo4j에만 저장되며 DuckDB fallback에서는 무시 |

> **group_id 마이그레이션**: `ensureSchema()`에서 기존 Entity 노드 중 `group_id`가 없는 경우 `SET e.group_id = 'default'`로 마이그레이션한다.

### `:Chunk`

DuckDB `vdb` 테이블과 동일 스키마.

| 속성 | 타입 | 설명 |
|------|------|------|
| chunk_id | STRING | PK |
| source_node_id | STRING | 소스 노드 ID |
| source | STRING | 출처 |
| source_uri | STRING | 원본 URI |
| content | STRING | 청크 텍스트 |
| embedding | LIST<FLOAT> | 임베딩 벡터 (1024dim, KURE-v1) |
| created_at | INTEGER | 생성 시각 (Unix timestamp) |
| doc_id | STRING | 문서 ID |
| chunk_index | INTEGER | 청크 인덱스 |
| content_hash | STRING | 콘텐츠 해시 (incremental indexing) |
| seen_token | STRING | 활성 청크 마킹 |

### `:Community`

| 속성 | 타입 | 설명 |
|------|------|------|
| id | INTEGER | PK |
| level | INTEGER | 계층 레벨 |
| parent_id | INTEGER | 부모 커뮤니티 ID |
| node_count | INTEGER | 멤버 노드 수 |
| edge_count | INTEGER | 내부 엣지 수 |
| modularity | FLOAT | Modularity Q 값 |
| created_at | INTEGER | 생성 시각 (Unix timestamp) |

### `:CommunityReport`

| 속성 | 타입 | 설명 |
|------|------|------|
| community_id | INTEGER | 커뮤니티 ID |
| title | STRING | 리포트 제목 (LLM 생성) |
| summary | STRING | 리포트 요약 (LLM 생성) |
| key_entities | STRING | 핵심 엔티티 (JSON 문자열) |
| created_at | INTEGER | 생성 시각 (Unix timestamp) |

### `:IngestState`

| 속성 | 타입 | 설명 |
|------|------|------|
| source | STRING | 소스 (slack/linear/notion/...) |
| resource_id | STRING | 리소스 ID |
| watermark | STRING | 워터마크 (마지막 처리 시각 등) |
| updated_at | INTEGER | 갱신 시각 (Unix timestamp) |

## 관계 타입

### `:RELATES_TO`

DuckDB `edges` 테이블과 동일 스키마. `(Entity)-[:RELATES_TO]->(Entity)`. **Temporal 기능**을 지원하여 팩트 변경 시 이전 엣지의 `valid_to`를 설정하고 새 엣지를 생성한다 (Graphiti bi-temporal 패턴 차용).

| 속성 | 타입 | 설명 |
|------|------|------|
| id | STRING | PK (UUID 또는 `source\|relation\|target`) |
| relation | STRING | 관계 유형 |
| description | STRING | 관계 설명 |
| weight | FLOAT | 가중치 |
| source | STRING | 출처 |
| category | STRING | 분류 |
| confidence | FLOAT | 신뢰도 |
| rank | STRING | 랭크 |
| created_by | STRING | 생성자 |
| source_uri | STRING | 원본 URI |
| valid_from | STRING | 유효 시작 (비어있으면 `UpsertEdge` 시 현재 시간으로 자동 설정) |
| valid_to | STRING | 유효 종료 (팩트 변경 시 이전 엣지의 `valid_to`를 현재 시간으로 설정하여 무효화) |
| provenance | STRING | 출처 정보 (JSON 문자열) |
| conflict_resolution | STRING | 충돌 해결 전략 |
| competing | STRING | 경합 정보 (JSON 문자열) |

> **Temporal 무효화**: `UpsertEdge`는 같은 `source_id + target_id + relation`을 가진 기존 엣지 중 `valid_to`가 비어있거나 NULL인(현재 유효한) 엣지의 `valid_to`를 현재 시간으로 설정한 후, 새 엣지를 MERGE한다. 무효화 실패는 non-fatal (경고 로그만 출력, 새 엣지 생성은 계속 진행).

### `:HAS_MEMBER`

`(Community)-[:HAS_MEMBER]->(Entity)`. 속성 없음.

### `:HAS_REPORT`

`(Community)-[:HAS_REPORT]->(CommunityReport)`. 속성 없음.

## 배치 쓰기 (UNWIND)

`migrate` 명령어와 배치 ingest에서 `UNWIND $batch AS row` Cypher로 대량 삽입.

```cypher
// Entity 배치 생성 (group_id 포함)
UNWIND $batch AS row
MERGE (e:Entity {id: row.id, group_id: row.group_id})
SET e.type = row.type, e.description = row.description, ...

// RELATES_TO 배치 생성
UNWIND $batch AS row
MATCH (src:Entity {id: row.source_id}), (tgt:Entity {id: row.target_id})
MERGE (src)-[r:RELATES_TO {id: row.id}]->(tgt)
SET r.relation = row.relation, ...

// Chunk 배치 생성 (임베딩 포함)
UNWIND $batch AS row
MERGE (c:Chunk {chunk_id: row.chunk_id})
SET c.content = row.content, c.embedding = row.embedding, ...
```

- 기본 배치 크기: 500 (`--batch-size` 플래그)
- 마이그레이션 시 임베딩은 DuckDB에서 직접 복사 (API 호출 0회, ~30초)
- Entity MERGE 시 `group_id`를 포함하여 에이전트별 그래프 분리 보장

## Neo4j 설정

- **Docker**: `neo4j-kg` 컨테이너, 포트 7474(HTTP)/7687(Bolt)
- **데이터 저장**: 로컬 폴더 bind mount `~/.hermes/plugins/hyuncello_kg/workspace/neo4j-data` → 컨테이너 `/data`
  - 이전: Docker named volume `neo4j-kg-data` → `/var/lib/docker/volumes/neo4j-kg-data/_data`
  - 전환 이유: 백업(Time Machine 자동), 검사(`ls`/`du` 바로 가능), 영속성(`docker volume prune`에 안 날아감), 이식성(폴더 복사)
  - 현재 규모: 1.6GB
- **heap**: 1GB (`NEO4J_server_memory_heap_max__size=1G`)
- **pagecache**: 1GB (`NEO4J_server_memory_pagecache_size=1G`)
- **config.yaml**:
  ```yaml
  neo4j:
    uri: "bolt://localhost:7687"
    username: "neo4j"
    password: ""  # NEO4J_PASSWORD env var에서 읽음
  ```
- **동시 쓰기**: Neo4j ACID 트랜잭션으로 멀티 에이전트 동시 쓰기 지원 (DuckDB는 단일 쓰기 잠금이었음)

### Docker 실행 (bind mount)

```bash
mkdir -p ~/.hermes/plugins/hyuncello_kg/workspace/neo4j-data

docker run -d --name neo4j-kg \
  -p 7474:7474 -p 7687:7687 \
  -v ~/.hermes/plugins/hyuncello_kg/workspace/neo4j-data:/data \
  -e NEO4J_AUTH=neo4j/<password> \
  -e NEO4J_server_memory_heap_initial__size=1G \
  -e NEO4J_server_memory_heap_max__size=1G \
  -e NEO4J_server_memory_pagecache_size=1G \
  neo4j:5
```

## 데이터 규모 (마이그레이션 후)

| 지표 | 수치 |
|------|------|
| `:Entity` 노드 | 73,000 |
| `:RELATES_TO` 관계 | 305,000 |
| `:Chunk` 노드 | 23,000 |
| 디스크 사용량 | 1.6GB |
| Hermes source 노드 (sync_turn/alembic) | 574 |
| Hermes source 엣지 (sync_turn/alembic) | 691 |
| 임베딩 차원 | 1024 (KURE-v1) |
