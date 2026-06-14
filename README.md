# hyuncello_kg

Hermes Agent용 개인 지식 그래프 MemoryProvider.

대화에서 자동으로 엔티티를 추출해 KG(지식 그래프)와 VDB(벡터 DB)에 동시 적재하고,  
3-way 병렬 검색(graph + keyword + vector) → RRF 병합으로 질의하는 파이프라인.

Go 코어 + Python NER 서버 + Python provider 래퍼 구조.

---

## 아키텍처

```
┌─────────────────────────────────────────────────────────────────┐
│                        Hermes Agent Session                     │
│                                                                 │
│  on_turn_start ──→ provider.prefetch(query)                    │
│  tool_call     ──→ kg_search / kg_insert / kg_factcheck         │
│  on_session_end──→ provider.alembic(user, assistant)           │
└──────────┬──────────────────────────────────────────────────────┘
           │ subprocess (Go binary)
           ▼
┌──────────────────────────────────────────────────────────────────┐
│                     hyuncello-kg (Go)                            │
│                                                                  │
│  ┌─ Ingest Pipeline ──────────────────────────────────────────┐ │
│  │  Source (Slack/Linear/Notion)                               │ │
│  │       → SourceChunker.Chunk() → []Chunk                     │ │
│  │       → ProcessChunks (2 goroutine 병렬):                  │ │
│  │           ├─ [VDB] embed batch → DuckDB vdb upsert         │ │
│  │           └─ [KG]  NER extract → Node/Edge upsert           │ │
│  └────────────────────────────────────────────────────────────┘ │
│                                                                  │
│  ┌─ Query Pipeline ───────────────────────────────────────────┐ │
│  │  3 goroutine 병렬:                                         │ │
│  │      GraphSearch    VectorSearch    KeywordSearch            │ │
│  │         ↓               ↓               ↓                  │ │
│  │      RRF Merge (k=60, weight: graph=0.4/vec=0.4/kw=0.2)  │ │
│  │         ↓                                                    │ │
│  │      top-K 결과 반환                                         │ │
│  └────────────────────────────────────────────────────────────┘ │
│                                                                  │
│  Storage: DuckDB (nodes / edges / vdb 테이블)                   │
└──────────────────────────────────────────────────────────────────┘

┌──────────────────────────────────────────────────────────────────┐
│               NER Servers (Python, 독립 프로세스)                │
│                                                                  │
│  Tier 1: GLiNER (:9999) — Zero-shot NER (레이블 유연)          │
│  Tier 2: Kiwi   (:9998) — 한국어 형태소 분석 (NNP/NNG/SL)     │
│  Tier 3: MeCab  (:9997) — MeCab POS 태깅 (NNP/NNG/SL 화이트리스트) │
│          ↳ 서버 불가 시 Tier 4 heuristic 폴백 (한국어 3글자+, 영어 대문자) │
│                                                                  │
│  병합: 상위 티어 우선, 하위는 미검출 엔티티만 보강              │
│  유휴 자동 종료 (IdleWatcher, 기본 600초)                        │
└──────────────────────────────────────────────────────────────────┘
```

---

## 데이터 흐름

### Ingest (적재)

```
Slack/Linear/Notion API
       ↓ fetch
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

- **구조화 메타데이터** (채널, 사용자, 프로젝트 등)는 청킹 없이 `UpsertStructuredNodes`로 직접 삽입
- **Notion**은 메타데이터만 KG 적재, 본문 추출 안 함

### Query (검색)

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
              ↓
         top-K 결과
```

- **GraphSearch**: `nodeDescCache`로 N+1 쿼리 방지
- **RRF 가중치**: graph=0.4, vector=0.4, keyword=0.2
- **PipelineMode**: `all`(기본) | `graph` | `vector` | `keyword`

---

## CLI 명령어

```bash
hyuncello-kg <command> [flags]

# 검색
hyuncello-kg query "로봇축구" --json --top-k 5 --mode all

# 노드 조회 (UUID 또는 description 이름)
hyuncello-kg get-node "김유현" --json
hyuncello-kg get-node "93cea624-..." --json

# 1-hop 그래프 순회 (UUID 또는 description)
hyuncello-kg hop "천영훈" --json --top-k 10

# 수동 삽입
hyuncello-kg insert "Nimbro" --type organization --source hermes

# 외부 소스 적재
hyuncello-kg ingest --source slack --channel C01234567 --limit 100
hyuncello-kg ingest --source linear --team SW2
hyuncello-kg ingest --source notion

# NER 독립 추출
hyuncello-kg extract "에이로봇은 로봇 플랫폼이다" --mode pipeline --json

# NER → KG upsert (풀 파이프라인)
hyuncello-kg alembic "에이로봇은 로봇 플랫폼이다" --json

# 통계
hyuncello-kg stats --json

# 버전
hyuncello-kg version
```

### ResolveNodeID (3단계 리졸브)

`get-node`와 `hop`은 이름 또는 UUID로 노드를 찾는다:

1. **UUID 정확 매치**: `WHERE id = $1`
2. **description 정확 매치**: `WHERE description = $1`
3. **description 부분 매치**: `WHERE description ILIKE '%'||$1||'%'`

---

## 3-Tier NER 파이프라인

| Tier | 엔진 | 포트 | 방식 | 특징 |
|------|------|------|------|------|
| 1 | GLiNER | :9999 | Zero-shot NER | 레이블=person/org/tech/concept, threshold=0.5 |
| 2 | Kiwi | :9998 | 한국어 형태소 | kiwipiepy, NNP/NNG/SL 추출 |
| 3 | MeCab | :9997 | MeCab POS 태깅 | 화이트리스트 NNP/NNG/SL만 통과 |
| 4 | Heuristic | — | 정규식 폴백 | MeCab 서버 불가 시. 한국어 3글자+, 영어 대문자 단어 |

**MeCab 화이트리스트**: NNP(고유명사), NNG(일반명사), SL(외래어)만 허용.  
NR(수사), NNBC(의존명사), VV(동사) 등 노이즈 태그 원천 차단.

**Heuristic Korean run**: 최소 3글자. 2글자(로봇, 축구 등)는 MeCab이 담당.

**병합 전략**:
- 상위 티어가 추출한 엔티티가 항상 우선
- 하위 티어는 상위와 이름이 겹치지 않는 엔티티만 보강
- 한국어 조사 후위 제거 (은/는/이/가/을/를/도/에/로)
- 하위 짧은 이름이 상위 긴 이름의 부분문자열이면 흡수 (예: "에이" → "에이로봇"에 흡수)

---

## Hermes Provider (Python)

`hermes/provider.py` — `HyuncelloKGMemoryProvider` 클래스

| 메서드 | 역할 |
|--------|------|
| `prefetch(query)` / `queue_prefetch(query)` | 대화 시작 시 관련 컨텍스트 비동기 prefetch |
| `kg_search(query, top_k)` | `query --json --top-k` 호출 |
| `kg_insert(name, ...)` | `insert --json --type --source hermes` 호출 |
| `kg_factcheck(name)` | `get-node --json` + `hop --json --top-k 10` 조합 |
| `alembic(user, assistant)` | 매 턴 종료 시 NER 추출 → KG upsert (비동기, `auto_sync` 설정) |
| `system_prompt_block()` | `stats --json` → KG 로드 상태를 시스템 프롬프트에 주입 |

Go 바이너리를 subprocess로 호출 (`_go_call`), 타임아웃 30초.

---

## 프로젝트 구조

```
hyuncello_kg/
├── cmd/hyuncello-kg/          # CLI 진입점 (cobra)
│   ├── main.go                #   서브커맨드 정의 + newPipeline 헬퍼
│   ├── ingest.go              #   ingest 서브커맨드
│   ├── main_test.go           #   단위 테스트
│   ├── phase3_tdd_test.go     #   reindex 삭제 검증 (5개)
│   ├── phase5_tdd_test.go     #   E2E 통합 테스트 (5개)
│   └── phase6_tdd_test.go     #   get-node/hop TDD (5개)
│
├── internal/
│   ├── model/                 # 도메인 모델
│   │   ├── node.go            #   Node (id, type, description, source, ...)
│   │   ├── edge.go            #   Edge (source_id, target_id, relation, ...)
│   │   ├── chunk.go           #   Chunk (source_uri, content, doc_id, ...)
│   │   └── result.go          #   SearchResult, QueryResult, HopResult
│   │
│   ├── store/                 # 스토리지 계층
│   │   ├── graph_store.go     #   GraphStore 인터페이스
│   │   ├── vector_store.go   #   VectorStore 인터페이스
│   │   ├── duckdb_graph.go   #   DuckDB 구현: GetNode, ResolveNodeID, Search1Hop, ...
│   │   └── duckdb_vector.go  #   DuckDB 구현: Search, Upsert, Embed, ...
│   │
│   ├── ingest/                # 소스 적재
│   │   ├── pipeline.go        #   IngestPipeline (Chunk→KG+VDB 병렬 쓰기)
│   │   ├── slack_ingest.go    #   Slack 메타데이터 직삽입
│   │   ├── linear_ingest.go   #   Linear 이슈/코멘트 적재
│   │   ├── notion_ingest.go  #   Notion 페이지 메타데이터 적재
│   │   ├── *_client.go        #   API 클라이언트
│   │   └── *_mapper.go        #   SourceDoc→Node/Edge 매핑
│   │
│   ├── extract/               # NER 추출
│   │   ├── pipeline.go        #   PipelineExtractor (3-tier 순차 + 병합)
│   │   ├── gliner.go          #   Tier 1: GLiNER HTTP 클라이언트
│   │   ├── kiwi.go            #   Tier 2: Kiwi HTTP 클라이언트
│   │   ├── mecab.go           #   Tier 3: MeCab HTTP + 화이트리스트 + heuristic 폴백
│   │   ├── dual.go            #   Tier 간 병합 + 조사 제거 + subsume 필터
│   │   ├── lazy_start.go      #   NER 서버 lazy 시작
│   │   └── llm_extract.go     #   LLM 기반 추출 (예비)
│   │
│   ├── query/                 # 검색
│   │   ├── pipeline.go        #   QueryPipeline (3-way 병렬)
│   │   ├── graph_search.go    #   GraphSearch + nodeDescCache
│   │   ├── vector_search.go   #   VectorSearch (cosine similarity)
│   │   ├── keyword_search.go  #   KeywordSearch (LIKE)
│   │   └── rrf.go             #   RRF 병합 (k=60)
│   │
│   └── chunk/                 # 청킹
│       ├── source_chunker.go  #   SourceChunker 인터페이스 + Slack/Linear/Notion 구현
│       ├── chunker.go         #   Chunker 기본 구조
│       └── chunker_md.go      #   SplitMarkdown (마크다운 분할)
│
├── config/                    # Go 설정 로더
│   ├── config.go             #   YAML + 환경변수 기반 설정
│   ├── keywords.yaml         #   Kiwi 사용자사전 (도메인 키워드)
│   ├── models.yaml           #   LLM/임베딩 모델 설정
│   ├── pipelines/            #   파이프라인별 설정 (graph/ingest/query)
│   └── sources/              #   소스별 설정 (slack/linear/notion)
│
├── hermes/                   # Hermes MemoryProvider (Python 3.10+)
│   ├── __init__.py           #   플러그인 진입점
│   └── provider.py           #   Go 바이너리 subprocess 래핑
│
├── ner/                      # NER 서버 (Python 3.11+)
│   ├── src/hyuncello_ner/
│   │   ├── gliner/           #   GLiNER 서버 (InferencePool 멀티프로세스)
│   │   ├── kiwi.py           #   Kiwi 서버
│   │   ├── mecab.py          #   MeCab 서버
│   │   ├── models.py         #   Token/Entity 데이터클래스
│   │   └── idle_watcher.py   #   유휴 자동 종료
│   └── pyproject.toml        #   hyuncello-ner 패키지
│
├── workspace/                # 런타임 데이터 (gitignore)
│   ├── duckdb_kg.duckdb     #   DuckDB 데이터베이스
│   └── config.yaml           #   런타임 설정 오버라이드
│
├── docs/                     # 문서
├── plugin.yaml               #   Hermes 플러그인 설정
├── go.mod                    #   github.com/hyuncello/kg (Go 1.26.4)
└── .env.example              #   환경변수 템플릿
```

---

## DuckDB 스키마

### nodes

| 컬럼 | 타입 | 설명 |
|------|------|------|
| id | VARCHAR (PK) | UUID |
| type | VARCHAR | person / organization / technology / concept / ... |
| description | VARCHAR | 엔티티 이름/표현 |
| source | VARCHAR | 출처 (slack / linear / notion / hermes / mecab / kiwi / gliner) |
| category | VARCHAR | 분류 |
| confidence | FLOAT | 신뢰도 |
| rank | INTEGER | 랭크 |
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
| rank | INTEGER | 랭크 |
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

---

## 환경변수

| 변수 | 설명 |
|------|------|
| `GLM_API_KEY` | LLM/임베딩 API 키 (llm.arobot4all.dev) |
| `SLACK_BOT_TOKEN` | Slack 봇 토큰 (xoxb-) |
| `SLACK_USER_TOKEN` | Slack 유저 토큰 (xoxp-) |
| `SLACK_APP_TOKEN` | Slack 앱 토큰 (xapp-) |
| `LINEAR_API_KEY` | Linear API 키 |
| `NOTION_API_KEY` | Notion API 키 |
| `HYKG_DB_PATH` | DuckDB 경로 오버라이드 |
| `HYKG_CONFIG_PATH` | 설정 파일 경로 오버라이드 |
| `NER_IDLE_TIMEOUT` | NER 서버 유휴 종료 시간(초, 기본 600) |

---

## 빌드 & 실행

```bash
# Go 바이너리 빌드
cd ~/.hermes/plugins/hyuncello_kg
go build -o bin/hyuncello-kg ./cmd/hyuncello-kg/

# 전체 테스트
go test ./...

# 쿼리
./bin/hyuncello-kg query "로봇축구" --json --top-k 5

# 통계
./bin/hyuncello-kg stats --json

# NER 서버 시작 (필요시)
cd ner && source .venv/bin/activate
gliner-server   # :9999
kiwi-server     # :9998
mecab-server    # :9997
```

---

## 현재 DB 규모

| 지표 | 수치 |
|------|------|
| 노드 | 11,564 |
| 엣지 | 28,757 |
| VDB 청크 | 11,548 |
| Slack 노드 | 11,315 (97%) |
| Linear 노드 | 160 |
| Notion 노드 | 73 |

---

## 개선 로드맵

- **Slack 본문 NER→triple 추출**: 현재 메타데이터 직삽입만 완료. 본문에서 관계 추출은 TODO
- **자동 사전 학습**: GLiNER hits → MeCab/Kiwi 학습 신호 auto_dict.jsonl 기록
- **별칭 정규화 강화**: AROBOT↔AeiROBOT 등 알려진 변형 자동 매핑 확장
- **DuckDB 인덱스 추가**: nodes.description, edges.source_id/target_id 등 쿼리 성능 개선
