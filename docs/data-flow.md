# 데이터 흐름

## Ingest (적재)

```
Slack/Linear/Notion API
       ↓ fetch (각 *_client.go)
   SourceDoc[]
       ↓ SourceChunker.Chunk()
   []Chunk
       ↓ ProcessChunks (2 goroutine 병렬)
   ┌─────────────────┬──────────────────────┐
   │   VDB 경로       │    KG 경로            │
   │                  │                      │
   │ embed batch(16)  │ NER worker pool(4)   │
   │      ↓           │      ↓               │
   │ DuckDB vdb       │ PipelineExtractor    │
   │   upsert         │  (GLiNER→Kiwi→MeCab) │
   │                  │      ↓               │
   │                  │ Node/Edge upsert     │
   └─────────────────┴──────────────────────┘
```

### VDB 경로
1. Chunk를 배치(기본 16개) 단위로 OpenAI 호환 `/v1/embeddings` API 호출
2. 임베딩 벡터(1024차원, KURE-v1)와 함께 DuckDB `vdb` 테이블에 upsert
3. `ON CONFLICT (chunk_id) DO UPDATE` — 같은 chunk_id면 갱신

### KG 경로
1. Worker pool(기본 4 goroutine)이 청크별로 NER 추출
2. `PipelineExtractor.Extract()` → 3-tier 순차 호출 (GLiNER→Kiwi→MeCab)
3. 추출된 엔티티 → `GraphStore.UpsertNode()` / `UpsertEdge()`
4. DuckDB `nodes`/`edges` 테이블에 upsert

### 구조화 메타데이터
채널, 사용자, 프로젝트 등 정형 데이터는 `UpsertStructuredNodes`로 청킹 없이 직접 삽입.
Notion은 메타데이터만 KG 적재, 본문 추출 안 함.

## Query (검색)

```
query 텍스트
       ↓
3 goroutine 병렬:
  ┌──────────────┬──────────────┬──────────────┐
  │ GraphSearch  │ VectorSearch │ KeywordSearch│
  │ nodes LIKE   │ cosine sim   │ vdb LIKE     │
  │ → 1-hop edge │ (embedding)  │ (텍스트)     │
  └──────┬───────┴──────┬───────┴──────┬───────┘
         ↓              ↓              ↓
       RRF Merge (k=60)
       weight: graph=0.4, vector=0.4, keyword=0.2
              ↓
         top-K 결과
```

### GraphSearch
1. 쿼리 키워드 추출
2. `nodes` 테이블 LIKE 매칭
3. 매칭 노드의 1-hop edge 순회
4. `nodeDescCache`로 이웃 노드 레이블 지연 로딩 (N+1 방지)

### VectorSearch
1. 쿼리 → 임베딩 API 호출
2. DuckDB `array_cosine_similarity`로 코사인 유사도 검색

### KeywordSearch
1. 키워드 → `vdb` 테이블 content LIKE 매칭

### RRF 병합
- 공식: `weight / (k + rank + 1)` (k=60)
- `doc_id` 기준 중복 제거 + 점수 누적
- top-K 잘라서 반환

## Hermes Provider 연동

```
Hermes Agent 세션
  │
  ├─ on_turn_start → prefetch(query) → Go query subprocess
  │
  ├─ tool_call → kg_search / kg_insert / kg_factcheck
  │                 ↓ Go subprocess
  │
  └─ on_session_end → alembic(user, assistant)
                       ↓ NER 추출 → KG upsert (비동기 스레드)
```
