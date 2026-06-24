# hyuncello_kg

Hermes Agent용 개인 지식 그래프 MemoryProvider.

대화에서 자동으로 엔티티+관계를 추출해 KG(지식 그래프)와 VDB(벡터 DB)에 동시 적재하고,
3-way 병렬 검색(graph + keyword + vector) → RRF 병합으로 질의하는 파이프라인.

Go 코어 + Python provider 래퍼 구조. 추출은 LLM(LightRAG 단일 패스) 기반, 저장은 Neo4j(주) + DuckDB(fallback).

---

## 아키텍처

```
┌─────────────────────────────────────────────────────────────────┐
│                        Hermes Agent Session                     │
│                                                                 │
│  on_turn_start ──→ provider.prefetch(query)                    │
│  tool_call     ──→ kg_search / kg_insert / kg_factcheck         │
│  on_turn_end   ──→ provider.sync_turn(user, assistant)         │
└──────────┬──────────────────────────────────────────────────────┘
           │ subprocess (Go binary)
           ▼
┌──────────────────────────────────────────────────────────────────┐
│                     hyuncello-kg (Go)                            │
│                                                                  │
│  ┌─ Ingest Pipeline ──────────────────────────────────────────┐ │
│  │  Source (Slack/Linear/Notion/RSS/Kakao/Hermes 대화)        │ │
│  │       → SourceChunker.Chunk() → []Chunk                    │ │
│  │       → ProcessChunks (2 goroutine 병렬):                  │ │
│  │           ├─ [VDB] embed batch → Neo4j/DuckDB vdb upsert   │ │
│  │           └─ [KG]  LLM extract → Node/Edge upsert          │ │
│  └────────────────────────────────────────────────────────────┘ │
│                                                                  │
│  ┌─ Hermes 대화 ingest (sync_turn) ───────────────────────────┐ │
│  │  on_turn_end → sync_turn(user, assistant)                  │ │
│  │       → alembic CLI → LLM 추출 (엔티티+관계)               │ │
│  │       → KG upsert (source="hermes")                        │ │
│  └────────────────────────────────────────────────────────────┘ │
│                                                                  │
│  ┌─ MCP 서버 (stdio + HTTP) ──────────────────────────────────┐ │
│  │  stdio: hyuncello-kg mcp                                   │ │
│  │  HTTP : hyuncello-kg mcp --transport http --addr :9100     │ │
│  │       → http://localhost:9100/mcp                          │ │
│  │       → https://kg-mcp.hyuncello.com/mcp (cloudflared)     │ │
│  │  도구: get_context, search, get_node, hop,                 │ │
│  │        create_node, create_edge, add_observation, stats    │ │
│  │  (8개, group_id 네임스페이스 + temporal + context templates) │ │
│  └────────────────────────────────────────────────────────────┘ │
│                                                                  │
│  ┌─ Query Pipeline ───────────────────────────────────────────┐ │
│  │  4 goroutine 병렬:                                         │ │
│  │      GraphSearch    VectorSearch    KeywordSearch  Community│ │
│  │      (fulltext BM25) (cosine sim)   (fulltext BM25)        │ │
│  │         ↓               ↓               ↓            ↓     │ │
│  │      RRF Merge (k=60, weight: graph=0.4/vec=0.4/kw=0.2)  │ │
│  │         ↓                                                    │ │
│  │      top-K 결과 반환                                         │ │
│  └────────────────────────────────────────────────────────────┘ │
│                                                                  │
│  Storage: Neo4j 5 (primary) / DuckDB (fallback)                 │
│           config.yaml의 neo4j.uri 설정 여부로 자동 분기          │
└──────────────────────────────────────────────────────────────────┘
```

---

## 데이터 흐름

### Ingest (적재)

```
[외부 소스]                          [Hermes 대화]
Slack/Linear/Notion/RSS/Kakao API    on_turn_end → sync_turn(user, assistant)
       ↓ fetch (각 *_client.go)              ↓ alembic CLI
   SourceDoc[]                          LLM 추출 (엔티티+관계)
       ↓ SourceChunker.Chunk()                ↓
   []Chunk                              source="hermes" 마킹
       ↓ ProcessChunks (2 goroutine 병렬)     ↓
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

- **외부 소스** (Slack/Linear/Notion/RSS/Kakao): API fetch → 청킹 → 병렬 적재
- **Hermes 대화** (sync_turn/alembic): 매 턴 종료 시 대화 내용(user+assistant)에서 LLM 추출 → KG upsert. `source="hermes"`로 마킹. `sync_turn`이 내부적으로 `alembic` CLI를 호출.
- **구조화 메타데이터** (채널, 사용자, 프로젝트 등)는 청킹 없이 `UpsertStructuredNodes`로 직접 삽입
- **Notion**은 메타데이터만 KG 적재, 본문 추출 안 함
- **KG 경로**: chunk당 LLM 1회 호출로 엔티티+관계 동시 추출 (LightRAG 스타일)

### Query (검색)

```
query 텍스트
       ↓
4 goroutine 병렬:
  ┌──────────────┬──────────────┬──────────────┬────────────┐
  │ GraphSearch  │ VectorSearch │ KeywordSearch│ Community  │
  │ fulltext     │ cosine sim   │ fulltext    │ fulltext   │
  │ → 1/2-hop    │ (embedding)  │ (chunk)     │ (entity)   │
  └──────┬───────┴──────┬───────┴──────┬───────┴─────┬──────┘
         ↓              ↓              ↓             ↓
       RRF Merge (k=60)
              ↓
         top-K 결과
```

- **GraphSearch**: Neo4j fulltext(`entity_fts`) → Lucene BM25 score → 1-hop/2-hop edge 순회
- **KeywordSearch**: Neo4j fulltext(`chunk_fts`) → Lucene BM25 score
- **RRF 가중치**: graph=0.4, vector=0.4, keyword=0.2
- **PipelineMode**: `all`(기본) | `graph` | `vector` | `keyword` | `community`
- **DuckDB fallback**: fulltext 인덱스가 없으므로 Go BM25 fallback 사용 (Score=0일 때)

---

## CLI 명령어

```bash
hyuncello-kg <command> [flags]

# 검색
hyuncello-kg query "로봇축구" --json --top-k 5 --mode all --depth 2

# 노드 조회 (UUID 또는 description 이름)
hyuncello-kg get-node "김유현" --json
hyuncello-kg get-node "93cea624-...-..." --json

# 1-hop / 2-hop 그래프 순회 (UUID 또는 description)
hyuncello-kg hop "천영훈" --json --top-k 10 --depth 2

# 수동 삽입
hyuncello-kg insert "Nimbro" --type organization --source hermes
hyuncello-kg insert "Alice" --type project --rel-source "Alice" --rel-target "김유현" --rel-type "member_of"

# 외부 소스 적재
hyuncello-kg ingest --source slack --channel C01234567 --limit 100
hyuncello-kg ingest --source linear --team SW2
hyuncello-kg ingest --source notion
hyuncello-kg ingest --source rss

# Raw 데이터 캐싱 (API 호출 없이 raw만 저장)
hyuncello-kg ingest --source slack --fetch-only
# Raw에서 추출만 재실행 (API 호출 0회)
hyuncello-kg ingest --source slack --from-raw latest

# LLM 추출 (엔티티+관계, 기본)
hyuncello-kg extract "에이로봇은 로봇 플랫폼이다" --json --gleaning 1

# NER 파이프라인 추출 (GLiNER+Kiwi, 로컬)
hyuncello-kg extract "에이로봇은 로봇 플랫폼이다" --json --mode ner

# LLM 추출 → KG upsert (엔티티+관계, LightRAG 단일 패스)
hyuncello-kg alembic "에이로봇은 로봇 플랫폼이다" --json

# DuckDB → Neo4j 마이그레이션
hyuncello-kg migrate --batch-size 500
hyuncello-kg migrate --dry-run

# 커뮤니티 감지 / 조회 / 리포트
hyuncello-kg community detect
hyuncello-kg community list
hyuncello-kg community show 3
hyuncello-kg community report --all --concurrency 4

# MCP 서버 (stdio)
hyuncello-kg mcp

# MCP 서버 (HTTP transport, Streamable HTTP)
hyuncello-kg mcp --transport http --addr :9100
#   엔드포인트: http://localhost:9100/mcp
#   외부 (cloudflared 터널): https://kg-mcp.hyuncello.com/mcp
#   도구 (8개): get_context, search, get_node, hop,
#              create_node, create_edge, add_observation, stats
#   group_id 네임스페이스 + temporal 필터 + context templates

# 통계
hyuncello-kg stats --json

# 버전
hyuncello-kg version
```

### ResolveNodeID (3단계 리졸브)

`get-node`와 `hop`은 이름 또는 UUID로 노드를 찾는다. 모든 단계에서 `group_id`로 필터링하여 해당 에이전트 그룹의 노드만 매칭한다:

1. **UUID 정확 매치**: `WHERE id = $1 AND e.group_id = $group_id`
2. **description 정확 매치**: `WHERE description = $1 AND e.group_id = $group_id`
3. **description 부분 매치**: `WHERE description ILIKE '%'||$1||'%' AND e.group_id = $group_id`

---

## 추출 (LLM + NER)

두 가지 추출 모드를 지원한다. 기본은 LLM 단일 패스, `--mode ner`로 NER 파이프라인 사용.

### LLM 추출 (기본)

- **엔진**: GLM-5.2-Instant (OpenAI 호환 `/v1/chat/completions`)
- **방식**: chunk당 LLM 1회 호출로 엔티티+관계 동시 추출 (LightRAG 스타일)
- **출력**: JSON (`entities` 배열 + `relations` 배열)
- **Gleaning**: `--gleaning` 플래그로 반복 추출(최대 3회) → 새 결과만 머지
- **엔티티 타입**: person, organization, location, event, concept, method, content, artifact, other
- **다국어**: 입력 텍스트와 동일한 언어로 description 작성

### NER 파이프라인 (`--mode ner`)

2-tier NER 파이프라인. LLM 호출 없이 로컬 NER 서버로 엔티티 후보 추출.

- **Tier 1: GLiNER** (HTTP :9999) — zero-shot, labels=person/org/tech/concept, threshold=0.5
- **Tier 2: Kiwi** (HTTP :9998) — 한국어 형태소 분석, NNP/NNG/SL 필터
- **MeCab**: 노이즈 원인으로 폐기 ("에", "플랫" 등 단편 추출)
- **후처리**: `PostProcess()` — 한국어 조사 제거 (`stripJosa`), 1글자 엔티티 필터
- **병합**: GLiNER 우선, Kiwi는 GLiNER가 잡지 못한 엔티티 보완

```bash
# LLM 추출 (기본)
hyuncello-kg extract "에이로봇은 로봇 플랫폼이다" --json

# NER 파이프라인 추출
hyuncello-kg extract "에이로봇은 로봇 플랫폼이다" --json --mode ner
```

**NER vs LLM 비교** (5샘플): NER+LLM이 평균 +2.2 엔티티, +2.0 관계 더 잡음. 시간 +1.7s.
상세: [docs/ner-llm-comparison.md](docs/ner-llm-comparison.md)

**`python/ner/` 디렉토리**: GLiNER + Kiwi Python 서버 (활성). MeCab 서버는 폐기.

---

## Hermes Provider (Python)

`python/hermes/provider.py` — `HyuncelloKGMemoryProvider` 클래스

| 메서드 | 역할 |
|--------|------|
| `prefetch(query)` / `queue_prefetch(query)` | 대화 시작 시 관련 컨텍스트 비동기 prefetch |
| `kg_search(query, top_k)` | `query --json --top-k` 호출 |
| `kg_insert(name, ...)` | `insert --json --type --source hermes` 호출 |
| `kg_factcheck(name)` | `get-node --json` + `hop --json --top-k 10` 조합 |
| `sync_turn(user, assistant)` | 매 턴 종료 시 `alembic` 명령어 호출 → LLM 추출 → KG upsert (비동기, `auto_sync` 설정) |
| `system_prompt_block()` | `stats --json` → KG 로드 상태를 시스템 프롬프트에 주입 |

Go 바이너리를 subprocess로 호출 (`_go_call`), 타임아웃 30초.

- `sync_turn`: 매 턴 종료 시 대화 내용에서 엔티티/관계 추출 → KG upsert (Go `alembic` 명령어, 내부적으로 LLMExtractor 사용)
- `prefetch`: 대화 시작 시 KG 검색 결과 비동기 prefetch
- `kg_search`/`kg_insert`/`kg_factcheck`: Go 바이너리 subprocess 호출

Python 3.10+ 호환 (`Optional[X]` 사용, `X | None` 불가).

---

## 프로젝트 구조

```
hyuncello_kg/
├── cmd/hyuncello-kg/          # CLI 진입점 (30라인 — rootCmd + wire)
│   ├── main.go                #   rootCmd + AddCommand
│   ├── main_test.go           #   컴파일 검증
│   ├── phase3_tdd_test.go     #   reindex 삭제 검증
│   ├── phase5_tdd_test.go     #   E2E 통합 테스트
│   └── phase6_tdd_test.go     #   get-node/hop TDD
│
├── internal/
│   ├── cli/                   # cobra 커맨드 (16개 파일)
│   │   ├── version.go         #   version
│   │   ├── query.go           #   query (KG²RAG)
│   │   ├── stats.go           #   stats
│   │   ├── hop.go             #   hop (1/2-hop 순회)
│   │   ├── get_node.go        #   get-node
│   │   ├── extract.go         #   extract (LLM/NER/hybrid)
│   │   ├── insert.go          #   insert (수동 삽입)
│   │   ├── alembic.go         #   alembic (추출+삽입)
│   │   ├── community.go       #   community (detect/list/show/report)
│   │   ├── migrate.go         #   migrate (DuckDB→Neo4j)
│   │   ├── stores.go          #   openStores (store 팩토리)
│   │   ├── pipeline.go        #   NewIngestCmd + NewPipeline
│   │   ├── slack.go           #   ingestSlack
│   │   ├── linear.go          #   ingestLinear
│   │   ├── notion.go          #   ingestNotion
│   │   ├── kakao.go           #   ingestKakao
│   │   └── rss.go             #   ingestRSS
│   │
│   ├── mcpserver/             # MCP 서버 (mark3labs/mcp-go)
│   │   ├── server.go          #   RunMCP + NewMCPServer + withGroupID
│   │   ├── cmd.go             #   NewMCPCmd (cobra)
│   │   ├── read.go            #   search, get_node, hop, stats, get_context
│   │   ├── write.go           #   create_node, create_edge, add_observation
│   │   └── server_test.go     #   MCP 툴 등록 검증
│   │
│   ├── storeinit/             # store 초기화 (OpenStores, OpenGraphStoreOnly)
│   │   └── stores.go          #   Neo4j 우선, DuckDB fallback
│   │
│   ├── store/                 # 스토리지 인터페이스 + 구현체
│   │   ├── graph_store.go     #   GraphStore 인터페이스
│   │   ├── vector_store.go    #   VectorStore 인터페이스
│   │   ├── search_store.go    #   SearchStore 인터페이스
│   │   ├── neo4j/             #   Neo4j 구현 (graph, search, vector)
│   │   └── duckdb/            #   DuckDB 구현 (graph, search, vector)
│   │
│   ├── ingest/                # 소스 적재 파이프라인
│   │   ├── pipeline.go        #   IngestPipeline (Chunk→KG+VDB 병렬 쓰기)
│   │   ├── extractor_adapter.go #  extract.Extractor → ingest.Extractor 어댑터
│   │   ├── hybrid_adapter.go  #   HybridExtractor 어댑터
│   │   ├── entity_resolver.go #   Slack 엔티티 정규화 (UUID 수렴)
│   │   ├── raw_store.go       #   raw 데이터 캐싱 (fetch-only/from-raw)
│   │   ├── template.go        #   YAML 템플릿 시스템
│   │   ├── slack/             #   Slack (client, ingest, mapper, resolver, raw_data)
│   │   ├── linear/            #   Linear (client, ingest, mapper)
│   │   ├── notion/            #   Notion (client, ingest, mapper)
│   │   ├── rss/               #   RSS (client, ingest, mapper)
│   │   └── kakao/             #   Kakao (client, ingest, mapper, pbkdf2)
│   │
│   ├── chunk/                 # 청킹
│   │   ├── source_chunker.go  #   SourceChunker 인터페이스 + 공통 헬퍼
│   │   ├── slack_chunker.go   #   Slack (parent window)
│   │   ├── kakao_chunker.go   #   Kakao (parent window, epoch TS)
│   │   ├── linear_chunker.go  #   Linear (issue 단위)
│   │   ├── notion_chunker.go  #   Notion (markdown-aware)
│   │   ├── rss_chunker.go     #   RSS (item 단위)
│   │   ├── chunker.go         #   Chunker 기본 구조
│   │   └── chunker_md.go      #   SplitMarkdown (마크다운 분할)
│   │
│   ├── extract/               # 추출 (LLM + NER)
│   │   ├── extractor.go       #   Extractor 인터페이스 + Entity/Relation 타입
│   │   ├── llm_extract.go     #   LLMExtractor (LightRAG 단일 패스 + gleaning)
│   │   ├── gliner.go          #   GLiNER HTTP 클라이언트 (tier 1, zero-shot)
│   │   ├── kiwi.go            #   Kiwi HTTP 클라이언트 (tier 2, 한국어 형태소)
│   │   ├── pipeline.go        #   PipelineExtractor (2-tier merge + PostProcess)
│   │   └── lazy_start.go      #   NER 서버 lazy 시작 (launchd)
│   │
│   ├── query/                 # 검색
│   │   ├── pipeline.go        #   QueryPipeline (4-way 병렬: graph+keyword+vector+community)
│   │   ├── graph_search.go    #   GraphSearch (fulltext → 1-hop/2-hop)
│   │   ├── vector_search.go   #   VectorSearch (cosine similarity)
│   │   ├── keyword_search.go  #   KeywordSearch (fulltext BM25 + Go fallback)
│   │   ├── community.go       #   CommunitySearch + Louvain (Go 메모리)
│   │   ├── community_report.go #  커뮤니티 LLM 리포트 생성
│   │   ├── reranker.go        #   LLM 기반 reranker
│   │   ├── budget.go          #   토큰 예산 관리 (tiktoken)
│   │   ├── rrf.go             #   RRF 병합 (k=60)
│   │   └── util.go            #   키워드 추출 등 유틸
│   │
│   ├── model/                 # 도메인 모델
│   │   ├── node.go            #   Node (id, type, description, source, group_id, ...)
│   │   ├── edge.go            #   Edge (source_id, target_id, relation, ...)
│   │   ├── chunk.go           #   Chunk (source_uri, content, doc_id, ...)
│   │   └── result.go          #   SearchResult, QueryResult, HopResult
│   │
│   └── textutil/              # 문자열 유틸
│       └── truncate.go       #   Truncate (UTF-8 rune boundary)
│
├── config/                    # Go 설정 로더
│   ├── config.go             #   YAML + 환경변수 기반 설정 + ReadEnvKeyValue
│   ├── models.yaml           #   LLM/임베딩 모델 설정
│   ├── pipelines/            #   파이프라인별 설정 (graph/ingest/query)
│   └── sources/              #   소스별 설정 (slack/linear/notion)
│
├── templates/                # YAML 템플릿 (P6)
│   ├── slack.yaml
│   ├── linear.yaml
│   ├── notion.yaml
│   └── kakao.yaml
│
├── python/                   # Python 서브프로젝트
│   ├── hermes/               #   Hermes MemoryProvider (Python 3.10+)
│   │   ├── __init__.py       #     패키지 진입점
│   │   └── provider.py       #     Go 바이너리 subprocess 래핑
│   └── ner/                  #   NER 서버 (Python 3.11+) — GLiNER + Kiwi
│       ├── src/hyuncello_ner/
│       │   ├── gliner/       #     GLiNER 서버 (zero-shot NER)
│       │   ├── kiwi.py       #     Kiwi 서버 (한국어 형태소)
│       │   ├── models.py     #     Token/Entity 데이터클래스
│       │   └── idle_watcher.py  #  유휴 자동 종료
│       └── pyproject.toml    #   hyuncello-ner 패키지
│
├── integrations/             # 외부 에이전트 라이프사이클 훅 (Layer 3)
│   ├── install.sh            #   자동 설치 (MCP 체크 → 백업 → JSON 병합 → 검증)
│   ├── uninstall.sh          #   자동 제거 (hyuncello-kg 훅만 선택 제거, OMX 보존)
│   ├── shared/               #   공통 스크립트 (Claude Code/Codex)
│   │   ├── mcp-client.sh     #     MCP HTTP 클라이언트 (curl)
│   │   ├── prefetch.sh       #     UserPromptSubmit → get_context
│   │   └── sync-turn.sh      #     Stop → create_node
│   ├── opencode/             #   OpenCode TypeScript 플러그인
│   │   └── src/index.ts      #     chat.message + event + system.transform
│   ├── claude-code/          #   Claude Code command hooks
│   │   └── settings.example.json
│   ├── codex/                #   Codex CLI command hooks (OMX 병합)
│   │   └── hooks.example.json
│   └── README.md             #   전체 통합 가이드
│
├── workspace/                # 런타임 데이터 (gitignore)
│   ├── neo4j-data/           #   Neo4j DB (bind mount)
│   ├── duckdb_kg.duckdb     #   DuckDB 데이터베이스 (fallback)
│   ├── raw/                  #   raw 데이터 캐시 (fetch-only)
│   │   └── slack/            #     slack/<timestamp>.json
│   └── config.yaml           #   런타임 설정 오버라이드
│
├── docs/                     # 문서
├── tests/                    # 통합 테스트 (ingest, integration, query, store)
├── plugin.yaml               #   Hermes 플러그인 설정
├── config.yaml               #   중앙 설정 (neo4j 섹션 포함)
├── go.mod                    #   github.com/hyuncello/kg (Go 1.26.4)
└── .env.example              #   환경변수 템플릿
```

### 패키지 의존성 방향

```
cmd/hyuncello-kg (main)
    ↓
internal/cli ←────────── internal/mcpserver
    ↓                        ↓
internal/storeinit ←─────────┘
    ↓
internal/store (interfaces)
    ↓
internal/store/duckdb, internal/store/neo4j (implementations)

internal/ingest ←── internal/chunk ←── internal/extract
    ↓
internal/model, internal/query
```

- **import cycle 없음**: `storeinit`이 `store` + `duckdb` + `neo4j`를 import (factory 패턴)
- **소스별 서브패키지**: 새 소스 추가 = `ingest/<source>/` + `chunk/<source>_chunker.go` + `cli/<source>.go`
- **한 패키지 = 한 책임**: `textutil` (문자열), `storeinit` (store 생성), `config` (설정)

---

## Neo4j 스키마 (primary)

`internal/store/neo4j_graph.go`의 `ensureSchema()` 기준.

### 제약조건 (Constraints)

| 이름 | 대상 | 설명 |
|------|------|------|
| `entity_id` | `(e:Entity)` | `e.id` UNIQUE |
| `chunk_id` | `(c:Chunk)` | `c.chunk_id` UNIQUE |
| `community_id` | `(c:Community)` | `c.id` UNIQUE |
| `ingest_state_key` | `(i:IngestState)` | `(i.source, i.resource_id)` UNIQUE |

### 인덱스

| 이름 | 종류 | 대상 | 설명 |
|------|------|------|------|
| `entity_fts` | FULLTEXT (Lucene) | `(e:Entity)` | `[e.id, e.description, e.type, e.aliases]` — BM25 score 반환 |
| `chunk_fts` | FULLTEXT (Lucene) | `(c:Chunk)` | `[c.content]` — BM25 score 반환 |
| `chunk_embedding` | VECTOR (HNSW) | `(c:Chunk)` | `c.embedding` (1024dim, cosine) |

### 노드 라벨 / 관계 타입

| 라벨/타입 | 속성 | 설명 |
|-----------|------|------|
| `:Entity` | id, type, description, source, category, confidence, rank, created_by, source_uri, valid_from, valid_to, provenance, aliases, merge_count, **group_id** | 엔티티 노드 (DuckDB `nodes`와 동일 스키마 + group_id). `group_id`는 에이전트별 그래프 네임스페이스 (기본 `"default"`, Neo4j에만 저장) |
| `:Chunk` | chunk_id, source, source_uri, content, embedding, doc_id, chunk_index, content_hash, seen_token, created_at | VDB 청크 (DuckDB `vdb`와 동일) |
| `:RELATES_TO` | id, relation, description, weight, source, category, confidence, rank, created_by, source_uri, valid_from, valid_to, provenance, conflict_resolution, competing | 엔티티 간 관계 (DuckDB `edges`와 동일). **Temporal**: `valid_from`/`valid_to`로 시간적 유효성 추적, `UpsertEdge` 시 기존 엣지 `valid_to` 무효화 후 새 엣지 생성 |
| `:Community` | id, level, parent_id, node_count, edge_count, modularity, created_at | 커뮤니티 |
| `:HAS_MEMBER` | — | `(Community)-[:HAS_MEMBER]->(Entity)` |
| `:CommunityReport` | community_id, title, summary, key_entities, created_at | 커뮤니티 리포트 |
| `:HAS_REPORT` | — | `(Community)-[:HAS_REPORT]->(CommunityReport)` |
| `:IngestState` | source, resource_id, watermark, updated_at | 적재 워터마크 |

### Neo4j 설정

- **Docker**: `neo4j-kg` 컨테이너, 포트 7474(HTTP)/7687(Bolt)
- **데이터 저장**: 로컬 폴더 bind mount `~/.hermes/plugins/hyuncello_kg/workspace/neo4j-data` → 컨테이너 `/data` (이전 Docker named volume `neo4j-kg-data`에서 전환)
  - 백업: Time Machine 자동 백업
  - 검사: `ls`/`du`로 로컬 폴더 바로 확인 가능
  - 영속성: `docker volume prune`에 데이터가 날아가지 않음
  - 이식성: 폴더 복사로 이동 가능
- **heap**: 1GB, **pagecache**: 1GB
- **config.yaml**:
  ```yaml
  neo4j:
    uri: "bolt://localhost:7687"
    username: "neo4j"
    password: ""  # NEO4J_PASSWORD env var에서 읽음
  ```
- **동시 쓰기**: Neo4j ACID 트랜잭션으로 멀티 에이전트 동시 쓰기 지원 (DuckDB는 단일 쓰기 잠금이었음)
- **group_id 네임스페이스**: `:Entity` 노드에 `group_id` 속성 (기본 `"default"`). 에이전트별 그래프 분리. `ensureSchema`에서 기존 데이터 마이그레이션 (`SET e.group_id = 'default'`). 모든 Cypher 쿼리에 `AND e.group_id = $group_id` 필터. DuckDB fallback에서는 무시 (공유 지식)
- **Temporal**: `:RELATES_TO` 엣지의 `valid_from`/`valid_to`로 시간적 유효성 추적. `UpsertEdge` 시 같은 source+target+relation의 기존 엣지 `valid_to`를 현재 시간으로 설정 (무효화) 후 새 엣지 생성. 검색 시 `WHERE (r.valid_to IS NULL OR r.valid_to = '' OR r.valid_to > $now)` 필터로 현재 유효한 엣지만 반환

---

## DuckDB 스키마 (fallback)

`config.yaml`에 `neo4j.uri`가 설정되지 않으면 DuckDB를 사용한다. 스키마는 기존과 동일.

### nodes

| 컬럼 | 타입 | 설명 |
|------|------|------|
| id | VARCHAR (PK) | UUID |
| type | VARCHAR | person / organization / technology / concept / ... |
| description | VARCHAR | 엔티티 이름/표현 |
| source | VARCHAR | 출처 (slack / linear / notion / hermes / llm) |
| category | VARCHAR | 분류 |
| confidence | FLOAT | 신뢰도 |
| rank | VARCHAR | 랭크 |
| created_by | VARCHAR | 생성자 |
| source_uri | VARCHAR | 원본 URI |
| valid_from / valid_to | VARCHAR | 유효기간 |
| provenance | VARCHAR | 출처 정보 (JSON 문자열) |
| aliases | VARCHAR | 별칭 목록 (JSON 배열 문자열) |
| merge_count | INTEGER | 병합 횟수 |

### edges

| 컬럼 | 타입 | 설명 |
|------|------|------|
| id | VARCHAR (PK) | UUID |
| source_id | VARCHAR | 출발 노드 ID |
| target_id | VARCHAR | 도착 노드 ID |
| relation | VARCHAR | 관계 유형 |
| description | VARCHAR | 관계 설명 |
| weight | FLOAT | 가중치 |
| source | VARCHAR | 출처 |
| category | VARCHAR | 분류 |
| confidence | FLOAT | 신뢰도 |
| rank | VARCHAR | 랭크 |
| created_by | VARCHAR | 생성자 |
| source_uri | VARCHAR | 원본 URI |
| valid_from / valid_to | VARCHAR | 유효기간 |
| provenance | VARCHAR | 출처 정보 (JSON 문자열) |
| conflict_resolution | VARCHAR | 충돌 해결 전략 |
| competing | VARCHAR | 경합 정보 (JSON 문자열) |

### vdb (벡터 DB)

| 컬럼 | 타입 | 설명 |
|------|------|------|
| chunk_id | VARCHAR (PK) | 청크 ID |
| source_node_id | VARCHAR | 소스 노드 ID |
| source | VARCHAR | 출처 |
| source_uri | VARCHAR | 원본 URI |
| content | VARCHAR | 청크 텍스트 |
| embedding | FLOAT[1024] | 임베딩 벡터 (KURE-v1) |
| created_at | TIMESTAMP | 생성 시각 |
| doc_id | VARCHAR | 문서 ID |
| chunk_index | INTEGER | 청크 인덱스 |
| content_hash | VARCHAR | 콘텐츠 해시 (incremental indexing) |
| seen_token | VARCHAR | 활성 청크 마킹 |

> DuckDB는 fulltext 인덱스가 없으므로 keyword/graph search 시 Go BM25 fallback을 사용한다 (Score=0일 때).
>
> **group_id / temporal 미지원**: DuckDB fallback은 Neo4j의 group_id 네임스페이스와 temporal 기능을 사용하지 않는다 (공유 지식, 시간 태그만 있고 자동 무효화 없음). `Node.GroupID` 필드는 존재하지만 DuckDB 쿼리에서는 무시된다.

---

## 환경변수

| 변수 | 설명 |
|------|------|
| `HYKG_LLM_API_KEY` (또는 `AROBOT_API_KEY`) | LLM/임베딩 API 키 (llm.arobot4all.dev) |
| `NEO4J_URI` | Neo4j Bolt URI (예: `bolt://localhost:7687`) |
| `NEO4J_USERNAME` | Neo4j 사용자명 (기본 `neo4j`) |
| `NEO4J_PASSWORD` | Neo4j 비밀번호 |
| `SLACK_BOT_TOKEN` | Slack 봇 토큰 (xoxb-) |
| `SLACK_USER_TOKEN` | Slack 유저 토큰 (xoxp-) |
| `SLACK_APP_TOKEN` | Slack 앱 토큰 (xapp-) |
| `LINEAR_API_KEY` | Linear API 키 |
| `NOTION_API_KEY` | Notion API 키 |
| `HYKG_DB_PATH` | DuckDB 경로 오버라이드 (fallback 시) |
| `HYKG_CONFIG_PATH` | 설정 파일 경로 오버라이드 |
| `HYKG_TEMPLATES_DIR` | YAML 템플릿 디렉토리 경로 |

> **변경됨**: `GLM_API_KEY` → `HYKG_LLM_API_KEY` (또는 `AROBOT_API_KEY`)

---

## 빌드 & 실행

```bash
# Go 바이너리 빌드
cd ~/.hermes/plugins/hyuncello_kg
go build -o bin/hyuncello-kg ./cmd/hyuncello-kg/

# 전체 테스트
go test ./...

# 쿼리 (Neo4j 사용 시 config.yaml에 neo4j.uri 설정)
./bin/hyuncello-kg query "로봇축구" --json --top-k 5

# 통계
./bin/hyuncello-kg stats --json

# DuckDB → Neo4j 마이그레이션 (API 호출 0회, 임베딩 직접 복사, ~30초)
./bin/hyuncello-kg migrate

# MCP 서버 시작
./bin/hyuncello-kg mcp
```

### Neo4j 실행 (Docker, bind mount)

```bash
# 로컬 폴더 bind mount (Time Machine 자동 백업, docker volume prune에 안 날아감)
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

> 이전 Docker named volume(`neo4j-kg-data`)에서 로컬 폴더 bind mount로 전환. 백업/검사/영속성/이식성 개선.

---

## 현재 DB 규모

| 지표 | 수치 |
|------|------|
| 노드 | 73,000 |
| 엣지 | 305,000 |
| VDB 청크 | 23,000 |
| 디스크 사용량 | 1.6GB |
| Slack 노드 | ~11,315 |
| Linear 노드 | ~160 |
| Notion 노드 | ~73 |
| Hermes 노드 (sync_turn/alembic) | 574 |
| Hermes 엣지 (sync_turn/alembic) | 691 |

---

## 개선 로드맵

P0~P7(관계 추출, multi-hop, community detection, reranker, 토큰 예산, gleaning, YAML 템플릿, MCP) 전부 완료.

추가 완료:
- ✅ Hermes 대화 sync_turn ingest (alembic) — 매 턴 종료 시 대화 내용에서 엔티티+관계 추출 → KG upsert (`source="hermes"`)
- ✅ MCP HTTP transport (Streamable HTTP) + launchd 서비스 (`com.hyuncello.kg-mcp`, `127.0.0.1:9100`) + cloudflared 터널 (`kg-mcp.hyuncello.com`)
- ✅ Neo4j bind mount 전환 (Docker named volume → 로컬 폴더 `workspace/neo4j-data`)
- ✅ MCP 쓰기 도구 추가 — `create_node`, `create_edge`, `add_observation` (에이전트가 대화 중 새로운 지식을 KG에 추가)
- ✅ MCP `get_context` 도구 추가 — 검색 + 1-hop 그래프 확장을 한 번에 수행 (Zep `get_user_context()` 패턴 참고)
- ✅ group_id 네임스페이스 (T28) — 에이전트별 그래프 분리. `Node.GroupID`, 모든 Cypher에 `AND e.group_id = $group_id` 필터, MCP 도구 8개 전부 `group_id` 파라미터 추가. Graphiti group_id 패턴 차용
- ✅ Temporal 기능 (T29) — valid_at/invalid_at 추적. `UpsertEdge`에서 기존 엣지 `valid_to` 무효화 후 새 엣지 MERGE, 검색에 temporal 필터, MCP `search`/`hop`에 `include_historical` 파라미터. Graphiti bi-temporal 패턴 차용
- ✅ Context Templates (T30) — `get_context` 도구에 `format` 파라미터 추가 (default/compact/json/detailed). Zep Context Templates 패턴 차용
- ✅ 외부 에이전트 라이프사이클 훅 (Layer 3) — `integrations/` 디렉토리. OpenCode (TypeScript 플러그인), Claude Code (command hooks), Codex (command hooks, OMX 병합). Hermes prefetch/sync_turn 패턴을 각 에이전트의 공식 확장 메커니즘에 삽입. `group_id`로 에이전트별 그래프 분리
- ✅ NER 파이프라인 복구 — 2-tier (GLiNER→Kiwi), MeCab 폐기, `PostProcess()` 조사 제거, `--mode ner` CLI
- ✅ Raw 데이터 캐싱 — `--fetch-only` (raw 저장만) / `--from-raw` (raw에서 추출만). Slack 구현 완료
- ✅ install.sh / uninstall.sh — 3 에이전트 자동 설치/제거 (MCP 체크, 백업, JSON 병합, idempotent)

**TODO**:
- NER+LLM 통합 추출 — NER 결과를 LLM 프롬프트에 힌트로 제공 (LLM 호출 1회 유지 + 정확도 향상)
- Raw 캐싱 Linear/Notion/RSS 확장 — Slack은 완료, 나머지 소스에 FetchOnly/IngestFromRaw 추가
- 전체 재수집 — Neo4j 초기화 후 NER+LLM으로 3개 병렬(Slack/Linear/Notion)
- Neo4j native fulltext 검증 (한국어 CJK analyzer 적용 검토)
- 하이브리드 단일 Cypher UNION (Go RRF → Cypher UNION으로 대체, ~500줄 → ~100줄)
- 배치 ingest 병렬화 (LLM 병렬 + Neo4j 동시 쓰기, GLM-5.2-Instant)
- RSS 실제 수집 (Engineering Blogs OPML + awesome-devblog YAML)
- JSON parse retry 로직 (GLM-5.2-Instant JSON 포맷 오류)
- Neo4j GDS 커뮤니티 감지 (현재 Go 메모리 Louvain → GDS로 대체)
- MCP 인증 (CF Access 또는 API key)
- group_id 기반 접근 제어 (에이전트별 권한 분리, T41)
- Zep 스타일 자동 Context Block 지능화 (최근 메시지 기반 자동 relevance detection)
- Episode 기반 provenance (모든 팩트의 출처 추적, Graphiti 패턴)

상세는 `docs/roadmap.md` 참고.
