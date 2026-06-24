# 아키텍처

## 전체 구조

Go 코어 + Python provider 래퍼의 2계층 구조. 추출은 LLM(LightRAG 단일 패스), 저장은 Neo4j(주) + DuckDB(fallback).

```
┌─────────────────────────────────┐
│  Hermes Agent (Python)          │
│  └─ provider.py (Go subprocess) │
├─────────────────────────────────┤
│  hyuncello-kg (Go)              │
│  ├─ ingest (Chunk→KG+VDB 병렬) │
│  ├─ sync_turn (대화→LLM→KG)    │
│  ├─ query (4-way RRF)          │
│  ├─ extract (LLM 단일 패스)     │
│  ├─ mcp (stdio + HTTP)         │
│  └─ store (Neo4j / DuckDB)     │
├─────────────────────────────────┤
│  Neo4j 5 (Docker, primary)      │
│  ├─ bind mount (workspace/      │
│  │   neo4j-data → /data)        │
│  ├─ Entity / RELATES_TO         │
│  ├─ Chunk (HNSW vector)         │
│  ├─ Community / CommunityReport │
│  └─ Fulltext (Lucene BM25)      │
├─────────────────────────────────┤
│  DuckDB (fallback, 단일 파일)   │
│  └─ nodes / edges / vdb         │
├─────────────────────────────────┤
│  외부 에이전트                  │
│  └─ kg-mcp.hyuncello.com        │
│     (cloudflared → :9100/mcp)   │
└─────────────────────────────────┘
```

`config.yaml`의 `neo4j.uri` 설정 여부로 Neo4j와 DuckDB를 자동 분기한다 (`cmd/hyuncello-kg/stores.go`).

## 패키지 구조

| 패키지 | 역할 |
|--------|------|
| `cmd/hyuncello-kg` | CLI 진입점 (cobra). 11개 서브커맨드 |
| `config` | YAML + 환경변수 기반 설정 로드 |
| `internal/model` | Node, Edge, Chunk, SearchResult 도메인 모델 |
| `internal/store` | GraphStore/VectorStore/SearchStore 인터페이스 + Neo4j/DuckDB 구현 |
| `internal/ingest` | IngestPipeline: 청크 → (LLM→KG) + (Embed→VDB) 병렬 |
| `internal/extract` | LLMExtractor: LightRAG 단일 패스 (엔티티+관계 동시 추출) |
| `internal/query` | 4-way 병렬 검색: graph+keyword+vector+community → RRF |
| `internal/chunk` | SourceChunker 인터페이스 + 소스별 청커 |
| `hermes` | Hermes MemoryProvider Python 래퍼 |
| `ner` | (legacy) Python NER 서버 — 더 이상 사용 안 함 |

## CLI 서브커맨드

| 명령어 | 설명 |
|--------|------|
| `query [text]` | 4-way RRF 검색 (`--mode all\|graph\|vector\|keyword\|community`, `--depth 1\|2`) |
| `get-node [id/name]` | 노드 조회 (UUID→description 폴백, `--json`) |
| `hop [node-id/name]` | 1-hop/2-hop 그래프 순회 (`--depth 1\|2`) |
| `insert [name]` | 수동 노드/엣지 삽입 (`--rel-source/--rel-target/--rel-type`로 엣지) |
| `ingest` | 외부 소스 적재 (`--source slack/linear/notion/rss/kakao`) |
| `extract [text]` | LLM 엔티티 추출 (`--gleaning 0~3`) |
| `alembic [text]` | LLM 추출 → KG upsert (엔티티+관계, LightRAG 단일 패스) |
| `migrate` | DuckDB → Neo4j 마이그레이션 (`--batch-size`, `--dry-run`) |
| `community` | 커뮤니티 감지/조회/리포트 (`detect`/`list`/`show`/`report`) |
| `mcp` | MCP 서버 (stdio + HTTP, mark3labs/mcp-go v0.55.0). `--transport stdio\|http`, `--addr :9100` |
| `stats` | KG 통계 (노드/엣지/VDB + 소스별 분포) |
| `version` | 버전 정보 |

## Ingest 파이프라인

### 외부 소스 (Slack/Linear/Notion/RSS/Kakao)

```
Source → API Fetch → SourceDoc[]
       → SourceChunker.Chunk() → []Chunk
       → ProcessChunks (2 goroutine 병렬)
           ├─ [VDB] embed batch(16) → Neo4j/DuckDB vdb upsert
           └─ [KG]  LLM worker pool(8) → Node/Edge upsert
```

- 구조화 메타데이터 (채널, 사용자, 프로젝트)는 `UpsertStructuredNodes`로 청킹 없이 직접 삽입
- Notion은 메타데이터만 KG, 본문 추출 안 함
- KG 경로: chunk당 LLM 1회 호출로 엔티티+관계 동시 추출 (LightRAG 스타일)

### Hermes 대화 (sync_turn/alembic)

```
on_turn_end → sync_turn(user, assistant)
       → alembic CLI 호출
       → LLMExtractor (엔티티+관계 동시 추출)
       → Node/Edge upsert (source="hermes")
```

- 매 턴 종료 시 Hermes 대화 내용(user+assistant)에서 LLM으로 엔티티+관계 추출 → KG upsert
- `sync_turn`이 내부적으로 `alembic` CLI 명령어를 호출 (provider.py → Go subprocess)
- 추출된 엔티티/관계는 `source="hermes"`로 마킹 (현재 DB에 노드 574개, 엣지 691개)
- 비동기 처리 (`auto_sync` 설정), 타임아웃 30초

## Query 파이프라인

```
query → 4 goroutine 병렬:
  GraphSearch    (fulltext entity_fts → Lucene BM25 → 1-hop/2-hop edge)
  VectorSearch   (임베딩 → cosine similarity, HNSW index)
  KeywordSearch  (fulltext chunk_fts → Lucene BM25)
  CommunitySearch(fulltext entity_fts → 커뮤니티 매칭)
→ RRF Merge (k=60, weight: graph=0.4/vec=0.4/kw=0.2)
→ (optional) LLM Reranker
→ (optional) Token Budget trim
→ top-K 결과
```

- PipelineMode: `all`(기본) | `graph` | `vector` | `keyword` | `community`
- `nodeDescCache`: graph search에서 이웃 노드 레이블 lazy fetch + 캐싱 → N+1 방지
- 2-hop 결과는 0.7x 가중치 (1-hop보다 낮게)
- DuckDB fallback: fulltext 인덱스가 없으므로 Go BM25 fallback 사용 (Score=0일 때)

## ResolveNodeID (3단계)

`get-node`과 `hop`에서 노드 식별:

1. UUID 정확 매치: `WHERE id = $1`
2. description 정확 매치: `WHERE description = $1`
3. description 부분 매치: `WHERE description ILIKE '%'||$1||'%'`

## LLM 추출 (LightRAG 단일 패스)

이전 3-Tier NER(GLiNER→Kiwi→MeCab) 파이프라인은 제거되었다.

- **엔진**: GLM-5.2-Instant (OpenAI 호환 `/v1/chat/completions`)
- **방식**: chunk당 LLM 1회 호출로 엔티티+관계 동시 추출
- **출력**: JSON (`entities` 배열 + `relations` 배열)
- **Gleaning**: `--gleaning` 플래그 (0=비활성, 최대 3) — 같은 텍스트 재추출 → 새 결과만 머지
- **엔티티 타입**: person, organization, location, event, concept, method, content, artifact, other
- **다국어**: 입력 텍스트와 동일한 언어로 description 작성

**삭제된 파일** (legacy NER): `gliner.go`, `kiwi.go`, `mecab.go`, `pipeline.go`, `relation_extract.go`, `dual.go` + 관련 테스트 6개

**`ner/` 디렉토리**: 코드에는 남아있지만 더 이상 사용하지 않는다 (legacy).

## SearchStore 인터페이스

`query` 패키지가 `*store.DuckDBGraphStore` 타입 단언으로 `QueryRows()`, `DB()`를 직접 참조하던 것을 추상화했다. `SearchStore` 인터페이스로 DuckDB/Neo4j 양쪽 구현이 가능하다.

```go
type SearchStore interface {
    GraphStore
    SearchNodesByKeywords(keywords []string, topK int) ([]NodeMatch, error)
    GetNodeEdges(nodeID string, topK int) ([]EdgeMatch, error)
    GetNodeDescByID(nodeID string) (string, error)
    SearchNodesByKeywords2Hop(keywords []string, topK int) ([]Hop2Match, error)
    SearchVDBByKeywords(keywords []string, topK int) ([]VDBMatch, error)
    GetAllEdgesForGraph() ([]EdgeForGraph, error)
    ClearAndSaveCommunities(communities []CommunityData) error
    GetCommunityMembers(communityID int) ([]string, error)
    ListAllCommunities() ([]CommunityData, error)
    SearchCommunitiesByKeywords(keywords []string, topK int) ([]CommunityMatch, error)
    ClearAndSaveCommunityReports(reports []CommunityReportData) error
    GetCommunityReportTitleSummary(communityID int) (title, summary string, err error)
}
```

- `DuckDBGraphStore`와 `Neo4jGraphStore` 모두 `SearchStore`를 구현 (컴파일 타임 단언)
- `NodeMatch.Score` / `VDBMatch.Score`: Neo4j fulltext의 경우 Lucene BM25 score, DuckDB의 경우 0 (Go fallback)

## Neo4j 스키마

`internal/store/neo4j_graph.go`의 `ensureSchema()` 기준. 상세는 `docs/reference/neo4j-schema.md` 참고.

- **제약조건**: `entity_id`, `chunk_id`, `community_id`, `ingest_state_key` UNIQUE
- **Fulltext 인덱스**: `entity_fts` (Entity: id/description/type/aliases), `chunk_fts` (Chunk: content) — Lucene BM25
- **Vector 인덱스**: `chunk_embedding` (HNSW, 1024dim, cosine)
- **노드 라벨**: `:Entity`, `:Chunk`, `:Community`, `:CommunityReport`, `:IngestState`
- **관계 타입**: `:RELATES_TO`, `:HAS_MEMBER`, `:HAS_REPORT`

## DuckDB 스키마 (fallback)

`config.yaml`에 `neo4j.uri`가 없으면 DuckDB를 사용. 상세는 `docs/reference/duckdb-schema.md` 참고.

- **nodes**: id(PK), type, description, source, category, confidence, rank, created_by, source_uri, valid_from/to, provenance, aliases, merge_count
- **edges**: id(PK), source_id, target_id, relation, description, weight, source, category, confidence, rank, created_by, source_uri, valid_from/to, provenance, conflict_resolution, competing
- **vdb**: chunk_id(PK), source_node_id, source, source_uri, content, embedding FLOAT[1024], created_at, doc_id, chunk_index, content_hash, seen_token

> DuckDB는 fulltext 인덱스가 없으므로 keyword/graph search 시 Go BM25 fallback을 사용한다.

## MCP 서버

`cmd/hyuncello-kg/mcp.go` — mark3labs/mcp-go v0.55.0 기반 MCP 서버. stdio와 HTTP transport를 모두 지원.

### Transport

| Transport | 명령어 | 엔드포인트 | 용도 |
|-----------|--------|-----------|------|
| stdio | `hyuncello-kg mcp` | stdin/stdout | 로컬 에이전트 직접 연결 |
| HTTP (Streamable HTTP) | `hyuncello-kg mcp --transport http --addr :9100` | `http://localhost:9100/mcp` | 원격/외부 에이전트 연결 |

- **프로토콜**: MCP 2025-03-26 Streamable HTTP
- **도구** (stdio/HTTP 공통, 4개): `search`, `get_node`, `hop`, `stats`
- **인증**: 현재 없음 (CF Access 또는 API key 추가 가능)

### 외부 노출 (launchd + cloudflared)

- **launchd 서비스**: `com.hyuncello.kg-mcp` plist
  - `127.0.0.1:9100` 바인딩 (로컬 전용)
  - `KeepAlive=true`, `RunAtLoad=true`
- **cloudflared 터널**: `kg-mcp.hyuncello.com` → `localhost:9100` 라우팅
  - 외부 에이전트가 `https://kg-mcp.hyuncello.com/mcp`로 접속 가능

## Hermes Provider

`hermes/provider.py` — Go 바이너리를 subprocess로 래핑:

- `kg_search` → `query --json --top-k`
- `kg_insert` → `insert --json --type --source hermes`
- `kg_factcheck` → `get-node --json` + `hop --json --top-k 10`
- `prefetch` / `queue_prefetch` — 대화 시작 시 비동기 prefetch
- `sync_turn` — 매 턴 종료 시 `alembic` 명령어 호출 → LLM 추출 → KG upsert (비동기)
- `system_prompt_block` — stats → 시스템 프롬프트에 KG 로드 상태 주입

Python 3.10+ 호환 (`Optional[X]` 사용, `X | None` 불가).

---

## 개선 로드맵 (2026-06-24 업데이트)

> P0~P7 전부 완료. Neo4j 마이그레이션 + LLM 추출 전환 이후 새 TODO.

### 완료된 항목 (P0~P7)

| 단계 | 항목 | 상태 |
|------|------|------|
| P0 | 관계(엣지) 추출 — LLM 트리플 추출 → Node/Edge 동시 upsert | ✅ |
| P1 | Multi-hop 검색 — 2-hop 그래프 순회 (`--depth 2`) | ✅ |
| P2 | Community Detection + Reports — Louvain(Go 메모리) + LLM 리포트 | ✅ |
| P3 | Reranker — LLM 기반 재평가 (`--rerank`) | ✅ |
| P4 | 토큰 예산 관리 — tiktoken-go (`--max-tokens`) | ✅ |
| P5 | Gleaning 루프 — 반복 추출 → 새 결과 머지 (`--gleaning`) | ✅ |
| P6 | YAML 템플릿 시스템 — `templates/` 디렉토리 | ✅ |
| P7 | MCP 서버 — mark3labs/mcp-go v0.55.0 (`mcp` 명령어) | ✅ |

### 추가 완료 (Neo4j 마이그레이션)

- ✅ Neo4j 5 스토어 구현 (`neo4j_graph.go`, `neo4j_vector.go`, `neo4j_search.go`)
- ✅ DuckDB → Neo4j 마이그레이션 도구 (`migrate` 명령어, ~30초, API 호출 0회)
- ✅ Lucene Fulltext BM25 검색 (`entity_fts`, `chunk_fts`) — CONTAINS 풀스캔 대체
- ✅ HNSW Vector 인덱스 (1024dim, cosine)
- ✅ SearchStore 인터페이스 추상화 (DuckDB/Neo4j 양쪽 구현)
- ✅ LLM 추출 전환 (3-Tier NER 제거 → GLM-5.2-Instant LightRAG 단일 패스)
- ✅ RSS ingest 추가 (`rss_ingest.go`, `rss_client.go`, `rss_mapper.go`)

### 추가 완료 (2026-06-24)

- ✅ Hermes 대화 sync_turn ingest (alembic) — 매 턴 종료 시 대화 내용에서 엔티티+관계 추출 → KG upsert (`source="hermes"`, 노드 574/엣지 691)
- ✅ MCP HTTP transport (Streamable HTTP) — `--transport http --addr :9100`, launchd 서비스 (`com.hyuncello.kg-mcp`), cloudflared 터널 (`kg-mcp.hyuncello.com`)
- ✅ Neo4j bind mount 전환 — Docker named volume `neo4j-kg-data` → 로컬 폴더 `workspace/neo4j-data` (백업/검사/영속성/이식성 개선)

### 새 TODO

- ⏳ Neo4j native fulltext 검증 (한국어 CJK analyzer 적용 검토)
- ⏳ 하이브리드 단일 Cypher UNION (Go RRF → Cypher UNION으로 대체, ~500줄 → ~100줄)
- ⏳ 배치 ingest 병렬화 (LLM 병렬 + Neo4j 동시 쓰기, GLM-5.2-Instant)
- ⏳ 재수집 (GLM-5.2 + 한국어 프롬프트 + Linear/Notion 본문)
- ⏳ RSS 실제 수집 (Engineering Blogs OPML + awesome-devblog YAML)
- ⏳ JSON parse retry 로직 (GLM-5.2-Instant JSON 포맷 오류)
- ⏳ Neo4j GDS 커뮤니티 감지 (현재 Go 메모리 Louvain → GDS로 대체)

### 유지 결정 (변경 안 함)

- **Go 단일 바이너리**: 운영상 최대 강점
- **RRF**: 이미 LightRAG `mix` 모드와 동급. 가중치 튜닝만 검토
- **DuckDB fallback**: Neo4j 장애 시 자동 fallback, persistent + SQL 쿼리 가능
