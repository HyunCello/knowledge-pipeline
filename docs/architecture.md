# 아키텍처

## 전체 구조

Go 코어 + Python NER 서버 + Python provider 래퍼의 3계층 구조.

```
┌─────────────────────────────────┐
│  Hermes Agent (Python)          │
│  └─ provider.py (Go subprocess) │
├─────────────────────────────────┤
│  hyuncello-kg (Go)              │
│  ├─ ingest (Chunk→KG+VDB 병렬) │
│  ├─ query (3-way RRF)          │
│  ├─ extract (3-tier NER 클라)   │
│  └─ store (DuckDB)             │
├─────────────────────────────────┤
│  NER Servers (Python, 독립)     │
│  ├─ GLiNER :9999               │
│  ├─ Kiwi   :9998               │
│  └─ MeCab  :9997               │
└─────────────────────────────────┘
```

## 패키지 구조

| 패키지 | 역할 |
|--------|------|
| `cmd/hyuncello-kg` | CLI 진입점 (cobra). 9개 서브커맨드 |
| `config` | YAML + 환경변수 기반 설정 로드 |
| `internal/model` | Node, Edge, Chunk, SearchResult 도메인 모델 |
| `internal/store` | GraphStore/VectorStore 인터페이스 + DuckDB 구현 |
| `internal/ingest` | IngestPipeline: 청크 → (NER→KG) + (Embed→VDB) 병렬 |
| `internal/extract` | 3-tier NER: GLiNER→Kiwi→MeCab + LLM 추출기 |
| `internal/query` | 3-way 병렬 검색: graph+keyword+vector → RRF |
| `internal/chunk` | SourceChunker 인터페이스 + 소스별 청커 |
| `hermes` | Hermes MemoryProvider Python 래퍼 |
| `ner` | Python NER 서버 (GLiNER/Kiwi/MeCab) |

## CLI 서브커맨드

| 명령어 | 설명 |
|--------|------|
| `query [text]` | 3-way RRF 검색 |
| `get-node [id/name]` | 노드 조회 (UUID→description 폴백, `--json`) |
| `hop [node-id/name]` | 1-hop 그래프 순회 (`ResolveNodeID` 3단계) |
| `insert [name]` | 수동 노드/엣지 삽입 |
| `ingest` | 외부 소스 적재 (`--source slack/linear/notion`) |
| `extract [text]` | NER 독립 추출 (`--mode pipeline/mecab/llm`) |
| `alembic [text]` | NER→KG upsert 풀 파이프라인 |
| `stats` | KG 통계 (노드/엣지/VDB + 소스별 분포) |
| `version` | 버전 정보 |

## Ingest 파이프라인

```
Source → API Fetch → SourceDoc[]
       → SourceChunker.Chunk() → []Chunk
       → ProcessChunks (2 goroutine 병렬)
           ├─ [VDB] embed batch(16) → DuckDB vdb upsert
           └─ [KG]  NER worker pool(4) → Node/Edge upsert
```

- 구조화 메타데이터 (채널, 사용자, 프로젝트)는 `UpsertStructuredNodes`로 청킹 없이 직접 삽입
- Notion은 메타데이터만 KG, 본문 추출 안 함

## Query 파이프라인

```
query → 3 goroutine 병렬:
  GraphSearch (nodes LIKE → 1-hop edge + nodeDescCache)
  VectorSearch (임베딩 → cosine similarity)
  KeywordSearch (vdb content LIKE)
→ RRF Merge (k=60, weight: graph=0.4/vec=0.4/kw=0.2)
→ top-K 결과
```

- PipelineMode: `all`(기본) | `graph` | `vector` | `keyword`
- `nodeDescCache`: graph search에서 이웃 노드 레이블 lazy fetch + 캐싱 → N+1 방지

## ResolveNodeID (3단계)

`get-node`과 `hop`에서 노드 식별:

1. UUID 정확 매치: `WHERE id = $1`
2. description 정확 매치: `WHERE description = $1`
3. description 부분 매치: `WHERE description ILIKE '%'||$1||'%'`

## 3-Tier NER

| Tier | 엔진 | 포트 | 방식 |
|------|------|------|------|
| 1 | GLiNER | :9999 | Zero-shot NER (레이블 유연, threshold=0.5) |
| 2 | Kiwi | :9998 | 한국어 형태소 (kiwipiepy) |
| 3 | MeCab | :9997 | MeCab POS 태깅 (화이트리스트 NNP/NNG/SL) |
| 4 | Heuristic | — | 폴백 (한국어 3글자+, 영어 대문자) |

병합: 상위 티어 우선, 하위는 미검출 엔티티만 보강, 조사 후위 제거, subsume 필터(짧은 이름이 긴 이름에 흡수).

## DuckDB 스키마

- **nodes**: id(PK), type, description, source, category, confidence, rank, created_by, source_uri, valid_from/to(VARCHAR), provenance(VARCHAR), aliases(VARCHAR), merge_count
- **edges**: id(PK), source_id, target_id, relation, description, weight, source, category, confidence, rank, created_by, source_uri, valid_from/to(VARCHAR), provenance(VARCHAR), conflict_resolution, competing(VARCHAR)
- **vdb**: chunk_id(PK), source_node_id, source, source_uri, content, embedding FLOAT[1024], created_at, doc_id, chunk_index

## Hermes Provider

`hermes/provider.py` — Go 바이너리를 subprocess로 래핑:

- `kg_search` → `query --json --top-k`
- `kg_insert` → `insert --json --type --source hermes`
- `kg_factcheck` → `get-node --json` + `hop --json --top-k 10`
- `prefetch` / `queue_prefetch` — 대화 시작 시 비동기 prefetch
- `alembic` — 매 턴 종료 시 NER 추출 → KG upsert (비동기)
- `system_prompt_block` — stats → 시스템 프롬프트에 KG 로드 상태 주입

Python 3.10+ 호환 (`Optional[X]` 사용, `X | None` 불가).
