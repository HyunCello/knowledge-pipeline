# hyuncello_kg Architecture

> Updated: 2026-06-12

## 1. 시스템 개요

Go 단일 바이너리 + Python 얇은 래퍼 아키텍처.

```
Hermes Agent
    │
    ▼
hermes/provider.py (GoBridge)
    │  subprocess 호출
    ▼
bin/hyuncello-kg (Go 바이너리)
    │  JSON stdout
    ▼
provider.py → JSON 파싱 → Hermes 반환
```

- Hermes는 provider.py의 `kg_search`, `kg_insert`, `kg_factcheck` 툴을 호출
- provider.py는 `_go_call()` 메서드로 `bin/hyuncello-kg` 서브커맨드를 subprocess 실행
- Go 바이너리가 모든 도메인 로직 처리, Python은 스키마 정의 + subprocess 래핑만 담당

## 2. Go 프로젝트 구조

```
hyuncello_kg/
├── cmd/hyuncello-kg/           ← Cobra CLI 진입점
│   ├── main.go                 ← 루트 + 8 서브커맨드
│   └── ingest.go               ← ingest 서브커맨드 (linear, notion, slack 분기)
├── internal/
│   ├── model/                  ← Node, Edge, Chunk, Result 구조체
│   ├── store/                  ← GraphStore/VectorStore 인터페이스 + DuckDB 구현
│   │   └── duckdb_graph.go     ← ensureSchema() 자동생성 추가
│   ├── query/                  ← QueryPipeline (3-way 병렬 + RRF)
│   ├── extract/                ← DualExtractor → PipelineExtractor (MeCab + Kiwi + GLiNER + LLM)
│   │   ├── pipeline.go         ← 3-tier NER 파이프라인
│   │   ├── gliner.go           ← GLiNER 제로샷 (포트 9999)
│   │   ├── kiwi.go             ← Kiwi 형태소 (포트 9998)
│   │   ├── mecab.go            ← MeCab (포트 9997)
│   │   ├── llm_extract.go      ← LLM triple 추출
│   │   ├── dual.go             ← DualExtractor 래퍼
│   │   └── lazy_start.go       ← NER 서버 idle 관리 (10분 타임아웃)
│   └── ingest/                 ← 소스별 ingest 파이프라인
│       ├── linear_client.go    ← Linear GraphQL 클라이언트
│       ├── linear_mapper.go    ← Linear→KG 매핑 (결정론적 UUID v5)
│       ├── linear_ingest.go    ← Linear 전체 파이프라인
│       ├── notion_client.go    ← Notion REST API 클라이언트 (v2022-06-28)
│       ├── notion_mapper.go    ← Notion→KG 매핑
│       ├── notion_ingest.go    ← Notion 전체 파이프라인
│       └── (slack_*.go)        ← TODO: T5
├── ner/                        ← Python NER 서버 (uv 환경)
├── config/config.go            ← 설정
├── config/base.yaml            ← 런타임 설정 (DB 경로, 임베딩 API 등)
├── go.mod, go.sum              ← github.com/hyuncello/kg, Go 1.26.4
└── bin/hyuncello-kg            ← 빌드 산출물 (0.1.0)
```

**8 서브커맨드**: search, insert, factcheck, sync, ingest, refine, export, stats

## 3. Python 레이어 (최소 잔존)

Python은 Hermes 플러그인 인터페이스 충족용으로만 존재.

- **hermes/provider.py** (229줄) — `GoBridge` subprocess 래퍼
  - `_go_call(subcmd, args)`: Go 바이너리 실행 → JSON stdout 파싱 → dict 반환
- **\_\_init\_\_.py** — re-export만
- **툴 스키마 정의**: `kg_search`, `kg_insert`, `kg_factcheck` 3개 툴의 입력/출력 스키마

Python 도메인 로직은 0줄. 모든 로직은 Go에 존재.

## 4. 스토리지 레이어

**DuckDB 단일 파일**: `workspace/duckdb_kg.duckdb`

### 테이블

- **nodes**: 15 컬럼 + JSON metadata
- **edges**: 16 컬럼 + JSON metadata × 2 (source/target 각각)
- **vdb**: 4 컬럼 + JSON metadata (임베딩 벡터 포함)

### 인덱스

1. 노드 ID 인덱스
2. 엣지 source 인덱스
3. 엣지 target 인덱스
4. VDB source 인덱스

### GraphML

- 읽기 전용 백업으로 보존
- 신규 쓰기는 DuckDB로만 발생

## 5. 쿼리 파이프라인

```
Query
  ├── graph_search    (1-hop 이웃 탐색)
  ├── vector_search   (코사인 유사도)
  └── keyword_search  (DuckDB LIKE)
      │
      ▼
  RRF 병합 (k=60)
      │
      ▼
  상위 N개 노드 + 관련 엣지 + 메타데이터
```

### RRF 가중치

| 경로 | 가중치 |
|---|---|
| graph_search | 0.4 |
| vector_search | 0.4 |
| keyword_search | 0.2 |

- graph = vector > keyword: 구조적·의미적 신호를 키워드 매칭보다 중시
- k=60: RRF 공식 `1/(k+rank)`에서 순위 영향력 조절

## 6. 데이터 소스 & Provenance

### 소스별 진입 방식

| 소스 | 진입 | confidence | 상태 |
|---|---|---|---|
| Linear | 직삽입 (Go ingest) | 0.90 | ✅ 144 nodes / 374 edges |
| Notion | 직삽입 (Go ingest) | 0.85 | ✅ 71 nodes / 69 edges |
| Slack | LLM triple 추출 | 0.65 | ⏳ TODO (T5) |
| Inbox | 타입별 (직삽입 or LLM) | 0.50~0.90 | ⏳ TODO (T6) |
| alembic (대화) | LLM 추출 | 0.70 | ⏳ TODO (T7) |

- **KG** = Source of Truth
- **Obsidian** = 출력 전용 (시각화 뷰어). 소스(입력)로 사용하지 않음
- **VDB** = KG와 동등한 1차 검색 파트너 (보조가 아님)
- **Inbox** = 외부 raw 데이터 수신구 (Telegram / iOS Shortcut / Slack #inbox)

### KG 현황 (신규 DuckDB, 2026-06-12)

- **Linear**: 144 nodes (7 users, 16 projects, ~121 issues), 374 edges
- **Notion**: 71 nodes (69 pages + 2 DB), 69 edges
- **Slack**: 미인덱싱 (T5 대기)
- **총계**: 215 nodes / 443 edges (ingest 완료분)

### 알려진 이슈

- **Linear NULL 바인딩**: 일부 노드에서 `could not bind parameter` 에러 (약 15개 노드 누락)
- **Notion API 버전**: `2025-09-03`에서 POST /query 400 → `2022-06-28` 고정

### Provenance 필드

- `origin` — 데이터 소스 (linear, notion, slack, inbox, hermes)
- `source_uri` — 원본 식별자
- `confidence` — 신뢰도 (0~1)
- `rank` — 소스 내 순위 (preferred/normal/deprecated)
- `valid_from` / `valid_to` — 시간 유효 범위
- `created_by` — 생성 주체 (system/llm_extract/sync_turn/manual)

## 7. 설계 결정

- **Go 단일 바이너리**: Python 60파일/12,905줄 → Go 단일 빌드 산출물. 배포·실행 단순화
- **DuckDB 영속화**: ACID + WAL 보장. GraphML 대비 8배 빠른 쿼리. JSON native 지원
- **ensureSchema() 자동생성**: NewDuckDBGraphStore 오픈 시 nodes/edges/vdb 테이블 자동 CREATE TABLE IF NOT EXISTS
- **3-tier NER 파이프라인**: GLiNER(제로샷) → Kiwi(형태소) → MeCab(보조). 3엔진 대칭 (CLI+Server). idle 10분 자동 종료
- **RRF 가중치**: graph=vector=0.4 > keyword=0.2. Graph(구조)와 VDB(의미)는 동등한 1차 신호. 키워드는 보조 신호
- **keyword_search DuckDB LIKE 우회**: FTS5 한글 토크나이저 한계로 DuckDB LIKE 사용. 정밀도는 낮으나 안정성 확보
- **Ingest 패턴**: GraphQL/REST 클라이언트 + 매핑 + 결정론적 UUID v5 + upsert
- **소스별 차등 진입**: Linear/Notion→직삽입(구조화), Slack→LLM triple(자유텍스트)
