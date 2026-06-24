# 데이터 흐름

## Ingest (적재)

### 외부 소스 (Slack/Linear/Notion/RSS/Kakao)

```
Slack/Linear/Notion/RSS/Kakao API
       ↓ fetch (각 *_client.go)
   SourceDoc[]
       ↓ SourceChunker.Chunk()
   []Chunk
       ↓ ProcessChunks (2 goroutine 병렬)
   ┌─────────────────┬──────────────────────┐
   │   VDB 경로       │    KG 경로            │
   │                  │                      │
   │ embed batch(16)  │ LLM worker pool(8)   │
   │      ↓           │      ↓               │
   │ Neo4j/DuckDB     │ LLMExtractor         │
   │   vdb upsert     │  (LightRAG 단일 패스) │
   │                  │      ↓               │
   │                  │ Node/Edge upsert     │
   └─────────────────┴──────────────────────┘
```

### Hermes 대화 (sync_turn/alembic)

```
on_turn_end → sync_turn(user, assistant)
       ↓ provider.py → Go alembic subprocess
       ↓ LLMExtractor.ExtractEntitiesAndRelations()
       ↓ chunk당 LLM 1회 호출 (LightRAG 단일 패스)
       ↓ 엔티티+관계 동시 추출 (JSON)
       ↓ Node/Edge upsert (source="hermes")
```

- 매 턴 종료 시 Hermes 대화 내용(user+assistant)에서 LLM으로 엔티티+관계 추출 → KG upsert
- `sync_turn`이 내부적으로 `alembic` CLI 명령어를 호출 (provider.py → Go subprocess)
- 추출된 엔티티/관계는 `source="hermes"`로 마킹 (현재 DB에 노드 574개, 엣지 691개)
- 비동기 처리 (`auto_sync` 설정), 타임아웃 30초
- `alembic` CLI 단독 실행도 가능: `hyuncello-kg alembic "텍스트"` → LLM 추출 → KG upsert

### VDB 경로
1. Chunk를 배치(기본 16개) 단위로 OpenAI 호환 `/v1/embeddings` API 호출
2. 임베딩 벡터(1024차원, KURE-v1)와 함께 Neo4j `:Chunk` 노드 / DuckDB `vdb` 테이블에 upsert
3. `content_hash` 기반 incremental indexing — 같은 chunk_id + 같은 hash면 임베딩 스킵
4. `seen_token` 마킹 → `SweepUnseen`으로 비활성 청크 정리

### KG 경로
1. Worker pool(기본 8 goroutine)이 청크별로 LLM 추출
2. `LLMExtractor.ExtractEntitiesAndRelations()` → chunk당 LLM 1회 호출 (LightRAG 단일 패스)
3. 엔티티+관계를 동시 추출 (JSON: `entities` 배열 + `relations` 배열)
4. 추출된 엔티티 → `GraphStore.UpsertNode()`, 관계 → `GraphStore.UpsertEdge()`
5. Neo4j `:Entity`/`:RELATES_TO` 또는 DuckDB `nodes`/`edges` 테이블에 upsert

### 구조화 메타데이터
채널, 사용자, 프로젝트 등 정형 데이터는 `UpsertStructuredNodes`로 청킹 없이 직접 삽입.
Notion은 메타데이터만 KG 적재, 본문 추출 안 함.

## Query (검색)

```
query 텍스트
       ↓
4 goroutine 병렬:
  ┌──────────────┬──────────────┬──────────────┬────────────┐
  │ GraphSearch  │ VectorSearch │ KeywordSearch│ Community  │
  │ fulltext     │ cosine sim   │ fulltext    │ fulltext    │
  │ → 1/2-hop    │ (HNSW)       │ (chunk)     │ (entity)   │
  └──────┬───────┴──────┬───────┴──────┬───────┴─────┬──────┘
         ↓              ↓              ↓             ↓
       RRF Merge (k=60)
       weight: graph=0.4, vector=0.4, keyword=0.2
              ↓
       (optional) LLM Reranker
              ↓
       (optional) Token Budget trim
              ↓
         top-K 결과
```

### GraphSearch
1. 쿼리 키워드 추출
2. Neo4j: `db.index.fulltext.queryNodes('entity_fts', ...)` → Lucene BM25 score
   DuckDB: `nodes` 테이블 LIKE 매칭 (Go BM25 fallback)
3. 매칭 노드의 1-hop edge 순회 (`--depth 2` 시 2-hop도 병합)
4. `nodeDescCache`로 이웃 노드 레이블 지연 로딩 (N+1 방지)
5. 2-hop 결과는 0.7x 가중치

### VectorSearch
1. 쿼리 → 임베딩 API 호출 (`query:` prefix)
2. Neo4j: HNSW vector index (`chunk_embedding`, 1024dim, cosine)
   DuckDB: `array_cosine_similarity`로 코사인 유사도 검색

### KeywordSearch
1. 키워드 → Neo4j: `db.index.fulltext.queryNodes('chunk_fts', ...)` → Lucene BM25 score
   DuckDB: `vdb` 테이블 content LIKE 매칭 (Go BM25 fallback)
2. Score=0이면 Go BM25 fallback 사용 (DuckDB 전용)

### CommunitySearch
1. 키워드 → `entity_fts` fulltext 매칭 → 매칭 엔티티가 속한 커뮤니티 조회
2. 커뮤니티 멤버 + 리포트(title/summary) 반환

### RRF 병합
- 공식: `weight / (k + rank + 1)` (k=60)
- `doc_id` 기준 중복 제거 + 점수 누적
- top-K 잘라서 반환

### Reranker (optional)
- `--rerank` 플래그 (기본 off)
- RRF 결과를 LLM에 먹여서 쿼리 관련성 재평가 (0~10 점수)
- 실패 시 RRF 순서 유지 (graceful fallback)

### Token Budget (optional)
- `--max-tokens` 플래그 (0=기본 32768, -1=비활성)
- tiktoken-go (cl100k_base)로 토큰 카운트
- 엔티티/관계/총 예산 분리 (30%/20%/50%)
- 예산 초과 시 결과 잘라내기 + 개별 결과 truncate

## Hermes Provider 연동

```
Hermes Agent 세션
  │
  ├─ on_turn_start → prefetch(query) → Go query subprocess
  │                                        (비동기 스레드, 다음 턴에서 join)
  │
  ├─ tool_call → kg_search / kg_insert / kg_factcheck
  │                 ↓ Go subprocess (alembic/query/insert/get-node/hop)
  │
  └─ on_turn_end → sync_turn(user, assistant)
                    ↓ Go alembic subprocess
                    ↓ LLM 추출 (엔티티+관계) → KG upsert (비동기 스레드)
                    ↓ source="hermes" 마킹
```

- `sync_turn`: 매 턴 종료 시 대화 내용(user+assistant)에서 엔티티/관계 추출 → KG upsert. Go `alembic` 명령어 호출 (내부적으로 LLMExtractor 사용). 추출 결과는 `source="hermes"`로 마킹 (현재 노드 574개, 엣지 691개).
- `prefetch`: 대화 시작 시 KG 검색 결과 비동기 prefetch (2주간 버그로 미작동하다가 수정됨).
- `kg_search`/`kg_insert`/`kg_factcheck`: Go 바이너리 subprocess 호출, 타임아웃 30초.

## MCP 서버 연동

```
[로컬 에이전트]                        [외부 에이전트]
  ↓ stdio                                ↓ HTTPS
hyuncello-kg mcp                       kg-mcp.hyuncello.com
  ↓ stdin/stdout                          ↓ cloudflared 터널
MCP 서버 (Go)                          localhost:9100/mcp
  ↓                                       ↓
  도구: get_context, search, get_node, hop,
        create_node, create_edge, add_observation, stats
        (8개, stdio/HTTP 공통)
        group_id 네임스페이스 + temporal 필터 + context templates
```

- **stdio transport**: `hyuncello-kg mcp` — 로컬 에이전트 직접 연결
- **HTTP transport**: `hyuncello-kg mcp --transport http --addr :9100` — MCP 2025-03-26 Streamable HTTP
- **launchd 서비스**: `com.hyuncello.kg-mcp` plist, `127.0.0.1:9100` 바인딩, `KeepAlive=true`, `RunAtLoad=true`
- **cloudflared 터널**: `kg-mcp.hyuncello.com` → `localhost:9100` 라우팅 (외부 에이전트 접속)
- **인증**: 현재 없음 (CF Access 또는 API key 추가 가능)
- **group_id**: 모든 읽기/쓰기 도구에 `group_id` 파라미터 (기본 `"default"`). `withGroupID()` 헬퍼로 `Neo4jGraphStore.GroupID`를 일시적으로 설정하고 `defer`로 복원. 에이전트별 그래프 분리
- **temporal**: `search`/`hop`에 `include_historical` 파라미터 (기본 false = 현재 유효한 엣지만). `UpsertEdge` 시 기존 엣지 `valid_to` 무효화
- **context templates**: `get_context`에 `format` 파라미터 (default/compact/json/detailed)
