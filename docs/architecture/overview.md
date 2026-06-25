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

`config.yaml`의 `neo4j.uri` 설정 여부로 Neo4j와 DuckDB를 자동 분기한다 (`internal/storeinit/stores.go`).

## 패키지 구조

| 패키지 | 역할 |
|--------|------|
| `cmd/hyuncello-kg` | CLI 진입점 (30라인 — rootCmd + wire) |
| `internal/cli` | cobra 커맨드 16개 (version/query/stats/hop/get-node/extract/insert/alembic/community/migrate + ingest 6개) |
| `internal/mcpserver` | MCP 서버 + 8개 도구 (read/write 분리) |
| `internal/storeinit` | store 팩토리 (OpenStores, OpenGraphStoreOnly) |
| `config` | YAML + 환경변수 기반 설정 로드 + ReadEnvKeyValue |
| `internal/model` | Node, Edge, Chunk, SearchResult 도메인 모델 |
| `internal/store` | GraphStore/VectorStore/SearchStore 인터페이스 |
| `internal/store/neo4j` | Neo4j 구현 (graph, search, vector) |
| `internal/store/duckdb` | DuckDB 구현 (graph, search, vector) |
| `internal/ingest` | IngestPipeline + 소스별 서브패키지 (slack/linear/notion/rss/kakao) |
| `internal/extract` | LLMExtractor: LightRAG 단일 패스 (엔티티+관계 동시 추출) |
| `internal/query` | 4-way 병렬 검색: graph+keyword+vector+community → RRF |
| `internal/chunk` | SourceChunker 인터페이스 + 소스별 청커 (분리) |
| `internal/textutil` | 문자열 유틸 (Truncate) |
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
| `mcp` | MCP 서버 (stdio + HTTP, mark3labs/mcp-go v0.55.0). `--transport stdio\|http`, `--addr :9100`. 8개 도구 (get_context, search, get_node, hop, create_node, create_edge, add_observation, stats), group_id 네임스페이스 + temporal + context templates |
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

`get-node`과 `hop`에서 노드 식별. 모든 단계에서 `group_id`로 필터링하여 해당 에이전트 그룹의 노드만 매칭한다.

1. UUID 정확 매치: `WHERE id = $1 AND e.group_id = $group_id`
2. description 정확 매치: `WHERE description = $1 AND e.group_id = $group_id`
3. description 부분 매치: `WHERE description ILIKE '%'||$1||'%' AND e.group_id = $group_id`

## LLM 추출 (LightRAG 단일 패스)

이전 3-Tier NER(GLiNER→Kiwi→MeCab) 파이프라인은 제거되었다.

- **엔진**: GLM-5.2-Instant (OpenAI 호환 `/v1/chat/completions`)
- **방식**: chunk당 LLM 1회 호출로 엔티티+관계 동시 추출
- **출력**: JSON (`entities` 배열 + `relations` 배열)
- **Gleaning**: `--gleaning` 플래그 (0=비활성, 최대 3) — 같은 텍스트 재추출 → 새 결과만 머지
- **엔티티 타입**: person, organization, location, event, concept, method, content, artifact, other
- **다국어**: 입력 텍스트와 동일한 언어로 description 작성

**삭제된 파일** (legacy NER): `gliner.go`, `kiwi.go`, `mecab.go`, `pipeline.go`, `relation_extract.go`, `dual.go` + 관련 테스트 6개

**`python/ner/` 디렉토리**: GLiNER + Kiwi Python 서버 (활성). MeCab 서버는 폐기.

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
- **group_id 필터**: Neo4j 구현에서 모든 검색 메서드가 `group_id`로 필터링 (`WHERE node.group_id = $group_id`). DuckDB 구현은 group_id 무시
- **temporal 필터**: Neo4j 구현의 `GetNodeEdges`, `SearchNodesByKeywords2Hop`, `Search1Hop`, `Search2Hop`은 현재 유효한 엣지만 반환 (`WHERE r.valid_to IS NULL OR r.valid_to = '' OR r.valid_to > $now`). DuckDB 구현은 temporal 필터 미적용

## Neo4j 스키마

`internal/store/neo4j_graph.go`의 `ensureSchema()` 기준. 상세는 `docs/reference/neo4j-schema.md` 참고.

- **제약조건**: `entity_id`, `chunk_id`, `community_id`, `ingest_state_key` UNIQUE
- **Fulltext 인덱스**: `entity_fts` (Entity: id/description/type/aliases), `chunk_fts` (Chunk: content) — Lucene BM25
- **Vector 인덱스**: `chunk_embedding` (HNSW, 1024dim, cosine)
- **노드 라벨**: `:Entity`, `:Chunk`, `:Community`, `:CommunityReport`, `:IngestState`
- **관계 타입**: `:RELATES_TO`, `:HAS_MEMBER`, `:HAS_REPORT`
- **group_id**: `:Entity` 노드에 `group_id` 속성 추가 (기본 `"default"`). 에이전트별 그래프 분리. `ensureSchema`에서 기존 데이터 마이그레이션 (`SET e.group_id = 'default'`)
- **Temporal**: `:RELATES_TO` 엣지의 `valid_from`/`valid_to`로 시간적 유효성 추적. `UpsertEdge` 시 같은 source+target+relation의 기존 엣지 `valid_to` 무효화 후 새 엣지 생성. 검색 시 `WHERE (r.valid_to IS NULL OR r.valid_to = '' OR r.valid_to > $now)` 필터

## DuckDB 스키마 (fallback)

`config.yaml`에 `neo4j.uri`가 없으면 DuckDB를 사용. 상세는 `docs/reference/duckdb-schema.md` 참고.

- **nodes**: id(PK), type, description, source, category, confidence, rank, created_by, source_uri, valid_from/to, provenance, aliases, merge_count
- **edges**: id(PK), source_id, target_id, relation, description, weight, source, category, confidence, rank, created_by, source_uri, valid_from/to, provenance, conflict_resolution, competing
- **vdb**: chunk_id(PK), source_node_id, source, source_uri, content, embedding FLOAT[1024], created_at, doc_id, chunk_index, content_hash, seen_token

> DuckDB는 fulltext 인덱스가 없으므로 keyword/graph search 시 Go BM25 fallback을 사용한다.
>
> **group_id / temporal 미지원**: DuckDB fallback은 Neo4j의 group_id 네임스페이스와 temporal 기능을 사용하지 않는다 (공유 지식, 시간 태그만 있고 자동 무효화 없음). `Node.GroupID` 필드는 존재하지만 DuckDB 쿼리에서는 무시된다.

## MCP 서버

`cmd/hyuncello-kg/mcp.go` — mark3labs/mcp-go v0.55.0 기반 MCP 서버. stdio와 HTTP transport를 모두 지원.

### Transport

| Transport | 명령어 | 엔드포인트 | 용도 |
|-----------|--------|-----------|------|
| stdio | `hyuncello-kg mcp` | stdin/stdout | 로컬 에이전트 직접 연결 |
| HTTP (Streamable HTTP) | `hyuncello-kg mcp --transport http --addr :9100` | `http://localhost:9100/mcp` | 원격/외부 에이전트 연결 |

- **프로토콜**: MCP 2025-03-26 Streamable HTTP
- **도구** (stdio/HTTP 공통, 8개): `get_context`, `search`, `get_node`, `hop`, `create_node`, `create_edge`, `add_observation`, `stats`
- **인증**: 현재 없음 (CF Access 또는 API key 추가 가능)

### 도구 파라미터 (group_id / temporal / format 지원)

| 도구 | 파라미터 | 비고 |
|------|----------|------|
| `get_context` | `query`, `top_k=5`, `group_id="default"`, `format="default"` | 검색 + 1-hop 확장. `format`: default\|compact\|json\|detailed |
| `search` | `query`, `top_k=10`, `mode=all`, `depth=1`, `rerank=false`, `group_id="default"`, `include_historical=false` | 3-way RRF. temporal 필터 |
| `get_node` | `node_id`, `group_id="default"` | 노드 상세 조회 |
| `hop` | `node_id`, `depth=1`, `top_k=10`, `group_id="default"`, `include_historical=false` | 그래프 순회. temporal 필터 |
| `create_node` | `name`, `type=concept`, `source=mcp`, `group_id="default"` | 엔티티 생성 (group_id 지정) |
| `create_edge` | `source_name`, `target_name`, `relation`, `description?`, `source=mcp`, `group_id="default"` | 관계 생성 (source/target을 group_id로 필터) |
| `add_observation` | `node_name`, `observation`, `group_id="default"` | 관찰 추가 (대상을 group_id로 필터) |
| `stats` | — | 통계 (group_id 미적용) |

- **group_id**: 에이전트별 그래프 네임스페이스. `withGroupID(gs, groupID)` 헬퍼로 `Neo4jGraphStore.GroupID`를 일시적으로 설정하고 `defer`로 복원. DuckDB 백엔드인 경우 무시
- **include_historical**: temporal 필터 제어 (기본 false = 현재 유효한 엣지만). 현재는 파라미터로만 받고 temporal 필터는 항상 적용 (T40에서 실제 동작 구현 예정)
- **format**: `get_context` 출력 포맷. `formatGetContext` → 4개 함수 분리 (`formatGetContextDefault`/`Compact`/`JSON`/`Detailed`)

### 외부 노출 (launchd + cloudflared)

- **launchd 서비스**: `com.hyuncello.kg-mcp` plist
  - `127.0.0.1:9100` 바인딩 (로컬 전용)
  - `KeepAlive=true`, `RunAtLoad=true`
- **cloudflared 터널**: `kg-mcp.hyuncello.com` → `localhost:9100` 라우팅
  - 외부 에이전트가 `https://kg-mcp.hyuncello.com/mcp`로 접속 가능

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

- `sync_turn`: 매 턴 종료 시 대화 내용(user+assistant)에서 엔티티/관계 추출 → KG upsert
- `prefetch`: 대화 시작 시 KG 검색 결과 비동기 prefetch
- `kg_search`/`kg_insert`/`kg_factcheck`: Go 바이너리 subprocess 호출, 타임아웃 30초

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

상세 설정은 [../integration/mcp.md](../integration/mcp.md) 참고.

## Entity Resolution

4-tier + 확장 resolver. 상세는 [../ingest/entity-resolution.md](../ingest/entity-resolution.md) 참고.

- **Tier 0**: Source URI exact match (References) → level4
- **Tier 1**: nameIndex exact match → level4
- **Tier 1.5a**: Channel activity index (자동, 데이터 기반) → level4, pending review
- **Tier 1.5b**: Context rules (YAML, 수동 fallback)
- **Tier 1.5c**: Global disambiguation (YAML)
- **Tier 2**: Korean normalization (성 떼기 + 호칭 stripping, person only) → level1
- **Tier 3**: Fuzzy match (JaroWinkler, entropy-gated, person only) → level1
- **Default**: 새 person 노드 (안전)

### Decision Log

자동 결정(channel activity)은 `pending`으로 기록 → 유저가 `review` CLI로 확인/확정/거부.

```bash
hyuncello-kg review list      # pending 목록
hyuncello-kg review confirm <id>  # 확정
hyuncello-kg review reject <id>   # 거부
```

### Resolver YAML 설정

| 파일 | 역할 | 커밋 |
|------|------|------|
| `config/resolver.yaml` | 시스템 기본값 | ✅ |
| `config/resolver.local.yaml` | 유저 오버라이드 | ❌ gitignored |

## Ingest 성능

48,862 메시지 전체 ingest: **30분** (이전 9시간 → 18배 개선). 상세는 [../ingest/performance.md](../ingest/performance.md) 참고.
