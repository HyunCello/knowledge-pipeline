# DuckDB 마이그레이션

> 2026-06-10 | GraphML + vdb_chunks.json → DuckDB 단일 파일

## 배경

현행 저장소 문제:
- GraphML: 7171노드 전체를 networkx로 메모리에 올림, 쿼리 Python loop (~5ms/1-hop), 크래시 시 깨짐
- vdb_chunks.json: 13MB 전체 로드 + base64 디코딩, 매 쿼리마다
- FTS5: 한글 토크나이저 미지원, 키워드 검색 0건
- provenance: origin 필드뿐, 출처/신뢰도 추적 불가

DuckDB 벤치마크 (직접 측정, 1K 노드/3K 엣지):
- 1-hop: **0.63ms**, 2-hop: 1.44ms
- 파일: 2MB, WAL+ACID
- KuzuDB 탈락: 14.5MB 오버헤드, Cypher 러닝커브

## 스키마

```sql
-- nodes
CREATE TABLE nodes (
    id              VARCHAR PRIMARY KEY,
    type            VARCHAR,
    description     VARCHAR,
    source          VARCHAR DEFAULT 'unknown',
    category        VARCHAR DEFAULT 'unstructured',
    confidence      DOUBLE DEFAULT 0.5,
    rank            VARCHAR DEFAULT 'normal',
    created_by      VARCHAR DEFAULT 'llm_extract',
    source_uri      VARCHAR,
    valid_from      BIGINT,
    valid_to        BIGINT DEFAULT 0,
    provenance      JSON,
    aliases         VARCHAR[],
    merge_count    INTEGER DEFAULT 0
);

-- edges
CREATE TABLE edges (
    id              VARCHAR PRIMARY KEY,
    source_id       VARCHAR,
    target_id       VARCHAR,
    relation        VARCHAR,
    weight          DOUBLE DEFAULT 1.0,
    description     VARCHAR,
    source          VARCHAR DEFAULT 'unknown',
    category        VARCHAR DEFAULT 'unstructured',
    confidence      DOUBLE DEFAULT 0.5,
    rank            VARCHAR DEFAULT 'normal',
    created_by      VARCHAR DEFAULT 'llm_extract',
    source_uri      VARCHAR,
    valid_from      BIGINT,
    valid_to        BIGINT DEFAULT 0,
    provenance      JSON,
    conflict_resolution VARCHAR DEFAULT 'no_conflict',
    competing       JSON
);

-- vdb (벡터 통합)
CREATE TABLE vdb (
    chunk_id        VARCHAR PRIMARY KEY,
    source_node_id  VARCHAR,
    source          VARCHAR,
    content         VARCHAR,
    embedding       FLOAT[1024],
    created_at      BIGINT,
    doc_id          VARCHAR,
    chunk_index     INTEGER
);

-- 인덱스
CREATE INDEX idx_nodes_source ON nodes(source);
CREATE INDEX idx_nodes_type ON nodes(type);
CREATE INDEX idx_nodes_valid ON nodes(valid_from, valid_to);
CREATE INDEX idx_edges_source_id ON edges(source_id);
CREATE INDEX idx_edges_target_id ON edges(target_id);
CREATE INDEX idx_vdb_source ON vdb(source);
```

## Provenance 기본값

| source | category | confidence | rank |
|--------|----------|-----------|------|
| linear | structured | 0.90 | preferred |
| notion | structured | 0.85 | preferred |
| obsidian | semi_structured | 0.80 | normal |
| slack | unstructured | 0.65 | normal |
| hermes | unstructured | 0.70 | normal |
| manual | structured | 0.95 | preferred |

## GraphML → DuckDB 필드 매핑

| GraphML | DuckDB | 변환 |
|--------|--------|------|
| entity_id | id | 그대로 |
| entity_type | type | 그대로 |
| description | description | 그대로 |
| source_id | source_uri | 첫 번째 URI |
| file_path | provenance.file_path | JSON으로 |
| created_at | valid_from | epoch 그대로 |
| origin | source | 추론 로직 (file_path/source_id 키워드 매칭) |
| (신규) | category | source별 자동 |
| (신규) | confidence | 디폴트 0.6 |
| (신규) | rank | normal |
| (신규) | created_by | llm_extract |
| (신구) | valid_to | 0 |

## ports/ 인터페이스 변경

현행 `get_graph() → nx.Graph`, `save()`, `invalidate()` 폐지.

신규:
```python
class GraphStore(Protocol):
    def get_node(self, id: str) -> dict | None: ...
    def get_neighbors(self, id: str, hops: int = 1) -> list[dict]: ...
    def upsert_node(self, id, type, description, source, category, confidence, rank, created_by, source_uri, provenance=None) -> bool: ...
    def upsert_edge(self, source_id, target_id, relation, **kwargs) -> bool: ...
    def bulk_insert_nodes(self, nodes: list[dict]) -> int: ...
    def bulk_insert_edges(self, edges: list[dict]) -> int: ...
    def stats(self) -> dict: ...
```

## 구현 단계

### Phase 0: 백업 + 마이그레이션
- [ ] `workspace/duckdb_kg.duckdb` 생성
- [ ] GraphML → nodes/edges 테이블 변환 스크립트
- [ ] vdb_chunks.json → vdb 테이블 변환
- [ ] 검증: 노드 7171 / 엣지 11664 수 동일

### Phase 1: ports/ 교체
- [ ] GraphStore Protocol 재정의
- [ ] `ports/duckdb_graph_store.py` 구현체
- [ ] `ports/duckdb_vector_store.py` 구현체
- [ ] `_KGClient` → DuckDB 백엔드

### Phase 2: hermes/ 수정
- [ ] provider.py: `_KGClient` → DuckDB GraphStore
- [ ] `insert_entity/insert_relation` → `upsert_node/upsert_edge`
- [ ] `save()`, `invalidate()` 제거
- [ ] `search_graph_direct` → SQL

### Phase 3: core/ 수정
- [ ] `refine/loader.py` → DuckDB 쿼리
- [ ] `query/graph_search.py` → DuckDB SQL
- [ ] `query/vector_search.py` → DuckDB vdb
- [ ] `query/keyword_search.py` → DuckDB LIKE (임시)
- [ ] `query/triple_query.py` → 새 GraphStore
- [ ] `index/*.py` → DuckDB 쓰기

### Phase 4: 검증
- [ ] 테스트 전체 통과
- [ ] 게이트웨이 재시작 + 실세션 동작
- [ ] 1-hop < 1ms 확인
- [ ] sync_turn insert 동작
- [ ] GraphML 읽기전용 보존

## 위험

| 위험 | 대응 |
|------|------|
| DuckDB 파일 손상 | WAL 자동 복구 + GraphML 백업 유지 |
| FLOAT[1024] 미지원 | BLOB fallback |
| networkx 직접 참조 잔존 | Phase 3에서 전부 교체 |
| 단일 프로세스 잠금 | Hermes는 단일 게이트웨이 → 문제 없음 |
