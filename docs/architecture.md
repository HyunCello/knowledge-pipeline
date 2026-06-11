# hyuncello_kg Architecture

> Updated: 2026-06-11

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
├── cmd/hyuncello-kg/main.go     ← Cobra CLI 진입점 (8 서브커맨드)
├── internal/
│   ├── model/                   ← Node, Edge, Chunk, Result 구조체
│   ├── store/                   ← GraphStore/VectorStore 인터페이스 + DuckDB 구현
│   ├── query/                   ← QueryPipeline (3-way 병렬 + RRF)
│   └── extract/                 ← DualExtractor (MeCab + LLM)
├── config/config.go             ← 설정
├── go.mod, go.sum               ← github.com/hyuncello/kg, Go 1.26.4
└── bin/hyuncello-kg             ← 빌드 산출물 (0.1.0)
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

| 소스 | 진입 | confidence |
|---|---|---|
| Linear | 직삽입 | 0.90 |
| Notion | 직삽입 | 0.85 |
| Slack | LLM triple 추출 | 0.65 |
| Inbox | 타입별 (직삽입 or LLM) | 0.50~0.90 |
| alembic (대화) | LLM 추출 | 0.70 |

- **KG** = Source of Truth
- **Obsidian** = 출력 전용 (시각화 뷰어). 소스(입력)로 사용하지 않음
- **VDB** = KG와 동등한 1차 검색 파트너 (보조가 아님)
- **Inbox** = 외부 raw 데이터 수신구 (Telegram / iOS Shortcut / Slack #inbox)

### Provenance 필드

- `origin` — 데이터 소스 (linear, notion, slack, inbox, hermes)
- `source_uri` — 원본 식별자
- `confidence` — 신뢰도 (0~1)
- `rank` — 소스 내 순위
- `valid_from` / `valid_to` — 시간 유효 범위
- `created_by` — 생성 주체

## 7. 설계 결정

- **Go 단일 바이너리**: Python 60파일/12,905줄 → Go 단일 빌드 산출물. 배포·실행 단순화
- **DuckDB 영속화**: ACID + WAL 보장. GraphML 대비 8배 빠른 쿼리. JSON native 지원
- **DualExtractor 전략**: MeCab 휴리스틱 우선 → 실패 시 LLM 폴백. 속도와 품질 밸런스
- **RRF 가중치**: graph=vector=0.4 > keyword=0.2. Graph(구조)와 VDB(의미)는 동등한 1차 신호. 키워드는 보조 신호
- **keyword_search DuckDB LIKE 우회**: FTS5 한글 토크나이저 한계로 DuckDB LIKE 사용. 정밀도는 낮으나 안정성 확보
