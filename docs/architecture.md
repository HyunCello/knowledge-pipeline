# hyuncello_kg Architecture Guide

> 작성일: 2026-06-10  
> 상태: 현재 구조 진단 + 목표 아키텍처 설계

---

## 1. 현재 구조 진단

### 1.1 코드 현황

| 영역 | 파일 수 | 총 라인 | 비고 |
|------|---------|---------|------|
| common/ | 9 | 1,449 | 인프라 (config, api, llm, embed, keyword_extractor) |
| index/ | 6 | 941 | 색인 (full, split, linear, notion, slack) |
| ingest/ | 5 | 1,147 | 수집 (base, cli, linear, notion, slack, orchestrator) |
| query/ | 8 | 868 | 검색 (triple_query, vector, graph, keyword, rrf, evaluate) |
| refine/ | 4 | 668 | 정제 (loader, cleaner, annotator, stats) |
| sync/ | 3 | 371 | 동기화 (kg_to_obsidian, moc, validator) |
| **플러그인** | 1 | **1,498** | **__init__.py 단일 파일** |
| **총계** | **36** | **5,454** | |

### 1.2 구조적 문제

#### 🔴 Critical — 안전성

| # | 문제 | 원인 | 번들 대비 |
|---|------|------|-----------|
| S1 | Write-behind 큐 없음 | sync_turn에서 직접 insert → 크래시 시 손실 | retaindb: SQLite-backed _WriteQueue |
| S2 | atexit 안전장치 없음 | 비정상 종료 시 백그라운드 작업 드레인 안 됨 | hindsight: atexit.register → writer join |
| S3 | 원자적 GraphML 저장 없음 | nx.write_graphml 직접 → 중간 크래시 시 파일 깨짐 | holographic: WAL fallback |

#### 🟡 Warning — 구조

| # | 문제 | 원인 | 번들 대비 |
|---|------|------|-----------|
| G1 | God Class (1,051줄) | HyuncelloKGMemoryProvider에 ABC 17개 + 커스텀 32개 전부 | holographic: __init__(408) + store(578) + retrieval(593) |
| G2 | _KGClient 책임 과다 | 9개 public 메서드 (조작+검색+저장 혼재) | holographic: MemoryStore(Repository) + FactRetriever(Strategy) |
| G3 | 플러그인↔파이프라인 경계 불명확 | sys.path 조작 + 직접 import | 번들: Port 인터페이스로 경계 |
| G4 | extraction 로직 중복 | 플러그인이 MeCab/LLM 추출 직접 구현 | common/keyword_extractor와 별개 |
| G5 | config 전역 싱글턴 | get_config() 어디서나 호출 | 번들: 생성자 주입 |
| G6 | 툴 스키마 하드코딩 | get_tool_schemas() 86줄 JSON 인라인 | 번들: 별도 스키마 파일 |

#### 🟢 Info — 최적화

| # | 문제 | 번들 대비 |
|---|------|-----------|
| O1 | 매턴 무조건 주입 | honcho: Cadence Gate |
| O2 | 검색 깊이 고정 | retaindb: Reasoning Heuristic |
| O3 | prefetch 결과 유통기한 없음 | honcho: Stale Thread/Result Guard |
| O4 | 다중 소스 중복 제거 없음 | retaindb: Overlay Builder |

### 1.3 현재 의존성 맵

```
플러그인 (__init__.py)
  ├── lazy import → hyuncello_kg.query.triple_query (triple_query_sync)
  ├── lazy import → hyuncello_kg.common.keyword_extractor (extract_keywords)
  ├── lazy import → hyuncello_kg.query.graph_search (invalidate_graph_cache)
  └── lazy import → hyuncello_kg.common.api (load_llm_credentials)

파이프라인 내부:
  query/triple_query → vector_search + graph_search + keyword_search → rrf
  ingest/orchestrator → slack_collector + linear_collector + notion_collector
  sync/kg_to_obsidian → refine/loader
  index/* → common/llm + common/keyword_extractor
```

**문제**: 플러그인이 파이프라인 내부 모듈을 11곳에서 try-except lazy import. 경계가 없음.

---

## 2. 목표 아키텍처: Hexagonal + Pipeline + CQRS

### 2.1 왜 이 조합인가

hyuncello_kg는 3가지 독립 차원의 구조적 요구를 가짐:

| 차원 | 요구 | 해결 패턴 |
|------|------|-----------|
| 외부 경계 | Hermes ↔ Domain ↔ Storage 분리 | **Hexagonal** (Ports & Adapters) |
| 데이터 흐름 | Ingest → Query → Refine → Sync 직렬 처리 | **Pipeline** (Filters & Pipes) |
| 쓰기/읽기 | 배치(쓰기) vs 실시간(읽기) 분리 | **CQRS** (Command Query Segregation) |

단일 패턴으로는 커버 불가. 3개를 직교로 겹침.

### 2.2 전체 구조도

```
                    ┌───────────────────────────────────────┐
                    │            Driving Adapters            │
                    │  HermesPlugin │ CLI │ WebAPI │ Test    │
                    └───────┬───────────────┬────────────────┘
                            │               │
              ┌─────────────▼───────────────▼─────────────┐
              │              Driving Ports                 │
              │  QueryPort   │  CommandPort  │ LifecyclePort
              │  search()    │  insert()     │  on_turn_start()
              │  factcheck() │  merge()      │  sync_turn()
              └───────┬───────────────┬────────────────┘
                      │               │
     ┌────────────────▼───────────────▼──────────────────┐
     │                    DOMAIN                          │
     │                                                   │
     │  ┌─── Pipeline: Command ────────────────────┐     │
     │  │  Collect → Extract → Validate → Persist   │     │
     │  │  (ingest)  (extract)  (gate)   (write)    │     │
     │  └────────────────────┬──────────────────────┘     │
     │                       │                             │
     │             ┌─────────▼──────────┐                  │
     │             │   Event Bus        │                  │
     │             │ (Write-Behind 큐)  │                  │
     │             └─────────┬──────────┘                  │
     │                       │ invalidate                  │
     │  ┌────────────────────▼──────────────────────┐     │
     │  │  Pipeline: Query ─────────────────────── │     │
     │  │  Refine → Retrieve → Merge → Format       │     │
     │  │  (query)  (triple)   (RRF)   (context)    │     │
     │  └───────────────────────────────────────────┘     │
     │                                                   │
     └───────────────────────┬───────────────────────────┘
                             │
              ┌──────────────▼──────────────────────┐
              │           Driven Ports              │
              │  GraphStore  │  VectorStore  │  TextStore
              │  (그래프)    │  (벡터)      │  (FTS5)
              └──────┬───────────────┬──────────────┘
                     │               │
     ┌───────────────▼───────────────▼───────────────┐
     │            Driven Adapters                    │
     │  GraphML │ SQLite │ Neo4j │ FAISS │ CloudVec  │
     └───────────────────────────────────────────────┘
```

### 2.3 Hexagonal — 외부 경계

#### Driving Ports (위쪽, 외부 → 도메인)

```python
# ports/query_port.py
class QueryPort:
    def search(self, query: str, top_k: int = 10, mode: str = "search") -> list[SearchResult]: ...
    def factcheck(self, entity_name: str) -> dict | None: ...

# ports/command_port.py
class CommandPort:
    def insert_entity(self, name: str, entity_type: str, description: str, origin: str) -> bool: ...
    def insert_relation(self, source: str, target: str, relation: str, ...) -> bool: ...

# ports/lifecycle_port.py
class LifecyclePort:
    def on_turn_start(self, turn_number: int, message: str) -> None: ...
    def prefetch(self, query: str) -> str: ...
    def sync_turn(self, user_content: str, assistant_content: str) -> None: ...
    def on_session_end(self, messages: list) -> None: ...
```

#### Driven Ports (아래쪽, 도메인 → 외부)

```python
# ports/graph_store.py
class GraphStore:
    def get_graph(self) -> nx.Graph: ...
    def upsert_node(self, node_id: str, attrs: dict) -> bool: ...
    def upsert_edge(self, source: str, target: str, attrs: dict) -> bool: ...
    def save(self) -> bool: ...
    def load(self) -> nx.Graph: ...

# ports/vector_store.py
class VectorStore:
    def upsert(self, id: str, embedding: list[float], metadata: dict) -> bool: ...
    def search(self, query_embedding: list[float], top_k: int) -> list[dict]: ...
    def delete(self, ids: list[str]) -> bool: ...

# ports/text_store.py
class TextStore:
    def build_index(self, documents: list[dict]) -> None: ...
    def search(self, query: str, top_k: int) -> list[dict]: ...
    def drop_index(self) -> None: ...
```

#### 효과

- 플러그인은 Driving Port만 호출 → 파이프라인 내부 구조를 모름
- Domain은 Driven Port만 호출 → GraphML/SQLite/Cloud 교체가 Domain에 영향 없음
- 테스트: Mock Adapter로 완전 격리

### 2.4 Pipeline — 내부 흐름

#### Command Pipeline (쓰기)

```
sync_turn → [Collect] → [Extract] → [Validate] → [Persist] → Event Bus
             메시지 수집  MeCab/LLM   품질게이트   Write-Behind 큐
```

각 필터는 독립 함수/클래스:
- **Collect**: user_content + assistant_content 정규화
- **Extract**: MeCab(2ms) → LLM 폴백 → 엔티티/관계 후보
- **Validate**: 10단계 품질 게이트 (길이/타입/confidence/블랙리스트/조사/숫자/네비게이션/날짜/중복/오리진)
- **Persist**: Event Bus에 EntityInserted/RelationAdded 이벤트 큐잉

#### Query Pipeline (읽기)

```
prefetch → [Refine] → [Retrieve] → [Merge] → [Format]
            쿼리 정제   3채널 병렬   RRF      컨텍스트 포맷
```

각 필터:
- **Refine**: MeCab 정제 + Multi-query 3변형 + Reasoning Heuristic
- **Retrieve**: Vector(0.4) + Graph N-hop(0.3) + Keyword FTS5(0.3) — asyncio.gather
- **Merge**: RRF 가중치 병합 + 매칭/이웃 분리 스코어링 + Temporal Decay
- **Format**: Context Budget + Content Level + Overlay 중복 제거

#### 효과

- 각 필터 독립 테스트/교체 가능
- 새 검색 전략 추가 = Retrieve 필터만 교체
- 새 품질 게이트 추가 = Validate 필터만 수정

### 2.5 CQRS — 쓰기/읽기 분리

```
Write Side (Command):                  Read Side (Query):
  CommandPort                           QueryPort
    │                                     │
    ▼                                     ▼
  Command Pipeline                      Query Pipeline
    │                                     │
    ▼                                     │
  Event Bus (Write-Behind 큐)             │
    │                                     │
    ├── EntityInserted                    │
    ├── RelationAdded                     │
    ├── EntityMerged                      │
    └── FactFeedbacked                    │
    │                                     │
    ▼ invalidate                          │
  ┌─────────────────────────────────────┐│
  │  Projections (재생 가능)            ││
  │  GraphML │ VectorDB │ FTS5 Index    ││
  └─────────────────────────────────────┘│
    │                                     │
    └─────────────────────────────────────┘
```

#### Event Bus = Write-Behind 큐

- SQLite `pending_events` 테이블에 모든 쓰기 이벤트 영속화
- 백그라운드 Single-Writer 스레드가 순차 처리
- 성공 시 DELETE, 실패 시 2초 후 재시도 (retaindb 패턴)
- 크래시 후 재시작 시 pending 행 자동 재생
- atexit.register → writer drain 보장 (hindsight 패턴)

#### Projections

- GraphML = 그래프 프로젝션 (NetworkX)
- VectorDB = 벡터 프로젝션 (KURE-v1/bge-m3)
- FTS5 = 텍스트 프로젝션 (키워드 인덱스)
- invalidate 시그널 → 프로젝션 갱신
- 전체 재생: pending_events → GraphML + VectorDB + FTS5 재구축

#### 효과

- 쓰기와 읽기가 완전 분리 → 경쟁 없음
- 크래시 안전성 (Event Store = 단일 소스 오브 트루스)
- 임의 시점 복구 (이벤트 재생)
- 디버깅: 이벤트 로그로 변경 이력 추적

---

## 3. 번들이 증명한 개별 패턴 매핑

### 3.1 안전성 패턴

| 패턴 | 출처 | 해결 문제 | hyuncello_kg 적용 |
|------|------|-----------|-------------------|
| **Write-Behind Queue** | retaindb | 크래시 데이터 손실 | Event Bus (SQLite pending_events) |
| **atexit Drain Hook** | hindsight | 비정상 종료 보호 | atexit.register → _drain_and_shutdown |
| **Single-Writer Loop** | hindsight | 경쟁 상태 | Event Bus 백그라운드 writer |
| **Embedded Retry** | hindsight | 연결 끊김 복구 | GraphStore 재연결 로직 |
| **원자적 저장** | holographic | 파일 손상 | tmp → rename 패턴 |

### 3.2 구조 패턴

| 패턴 | 출처 | 해결 문제 | hyuncello_kg 적용 |
|------|------|-----------|-------------------|
| **Repository** | holographic | 데이터 접근 캡슐화 | GraphStore Port |
| **Strategy** | holographic | 검색 전략 조합 | Query Pipeline Retrieve 필터 |
| **Adapter** | holographic | 내부↔외부 변환 | Driving Port 구현체 |
| **Overlay Builder** | retaindb | 다중 소스 중복 제거 | Query Pipeline Format 필터 |

### 3.3 Context 최적화 패턴

| 패턴 | 출처 | 해결 문제 | hyuncello_kg 적용 |
|------|------|-----------|-------------------|
| **Cadence Gate** | honcho | 무조건 매턴 주입 | LifecyclePort injection_cadence |
| **Multi-Pass Bail-out** | honcho | 비용 대비 효율 | Query Pipeline Retrieve 깊이 적응 |
| **Stale Guard** | honcho | 오래된 결과 오염 | prefetch 결과 유통기한 |
| **Reasoning Heuristic** | retaindb | 쿼리 복잡도 무시 | Refine 필터 depth 자동 조절 |

---

## 4. 목표 디렉토리 구조

### 4.1 플러그인 (~/.hermes/plugins/hyuncello_kg/)

```
~/.hermes/plugins/hyuncello_kg/
├── __init__.py           (~250줄)  Adapter: MemoryProvider ABC → Driving Port 호출
├── ports.py              (~150줄)  Driving Port 인터페이스 (Protocol)
├── command.py            (~200줄)  Command Pipeline: Collect → Extract → Validate
├── query_service.py      (~250줄)  Query Pipeline: Refine → Retrieve → Merge → Format
├── event_bus.py          (~200줄)  Write-Behind 큐 + Single-Writer + atexit
├── schemas.py            (~100줄)  툴 스키마 JSON
├── plugin.yaml
└── README.md
```

### 4.2 파이프라인 (~/.hermes/knowledge-pipeline/)

```
hyuncello_kg/
├── common/
│   ├── config.py         Config (생성자 주입 가능하도록 리팩)
│   ├── api.py            API 키 로더
│   ├── llm.py            LLM 클라이언트
│   ├── embed_client.py   임베딩 클라이언트
│   ├── base_api.py       API 클라이언트 베이스
│   ├── keyword_extractor.py  키워드/엔티티 추출 (공통)
│   ├── linear_api.py     Linear API
│   ├── notion_api.py     Notion API
│   └── slack_api.py      Slack API
├── ports/                          ← NEW
│   ├── __init__.py
│   ├── graph_store.py    GraphStore Protocol + GraphML Adapter
│   ├── vector_store.py   VectorStore Protocol + FAISS Adapter
│   └── text_store.py     TextStore Protocol + FTS5 Adapter
├── query/
│   ├── triple_query.py   오케스트레이터
│   ├── vector_search.py
│   ├── graph_search.py
│   ├── keyword_search.py
│   ├── rrf.py
│   ├── llm_generator.py
│   ├── evaluate.py
│   └── types.py
├── ingest/
├── refine/
├── sync/
├── index/
└── domain/                         ← NEW (Phase 3+)
    ├── models.py        Entity, Relation, Triple, Event
    ├── quality_gate.py  10단계 검증
    └── extraction.py    MeCab/LLM 추출 파이프라인
```

---

## 5. 마이그레이션 로드맵

### Phase 1 — 경계 확립 (Hexagonal) 🟡

**목표**: God Class 분해 + Port 인터페이스 정의

1. `ports/` 디렉토리 생성, GraphStore/VectorStore/TextStore Protocol 정의
2. 기존 query/graph_search.py, query/vector_search.py, query/keyword_search.py를 각각 Adapter로 래핑
3. 플러그인 __init__.py에서 Port 경유하도록 수정
4. God Class → __init__.py(250) + command.py(200) + query_service.py(250) + schemas.py(100)

**검증**: 모든 기존 테스트 통과 + 플러그인이 Port만 참조

### Phase 2 — 안전성 (CQRS + Event Bus) 🔴

**목표**: 크래시 안전성 확보

1. `event_bus.py` — SQLite pending_events + Single-Writer Loop + atexit drain
2. 원자적 GraphML 저장 (tmp → rename)
3. Command Pipeline: Validate → Event Bus → Persist
4. 크래시 후 pending 재생 로직

**검증**: 크래시 시뮬레이션 후 재시작 시 pending 이벤트 복구

### Phase 3 — 흐름 정리 (Pipeline) 🟢

**목표**: 파이프라인 체인 내부화

1. domain/ 디렉토리 생성, models.py + quality_gate.py + extraction.py
2. Command Pipeline 체인: Collect → Extract → Validate → Event Bus
3. Query Pipeline 체인: Refine → Retrieve → Merge → Format
4. Projection 재생 로직

**검증**: 파이프라인 간 함수 호출 (CLI 경유 없이)

### Phase 4 — 최적화 🟢

**목표**: Context 최적화

1. Cadence Gate (injection_cadence)
2. Reasoning Heuristic (쿼리 길이 → depth 자동 조절)
3. Stale Guard (prefetch 결과 유통기한)
4. Overlay Builder (다중 소스 중복 제거)
5. Temporal Decay
6. Trust 피드백 루프

**검증**: 토큰 사용량 비교 + 검색 품질 벤치마크

---

## 6. 핵심 설계 결정

| 결정 | 선택 | 이유 |
|------|------|------|
| Port 구현 방식 | Protocol (structural subtyping) | class 상속 불필요, 덕타이핑 |
| Event Store | SQLite | 로컬, 가볍고, 크래시 안전 (retaindb 증명) |
| Writer 모델 | Single-Writer Loop | 경쟁 없음, 순차 보장 (hindsight 증명) |
| Projection 갱신 | invalidate 시그널 | 명시적, 디버깅 쉬움 |
| Config | 생성자 주입 + YAML 오버라이드 | 전역 싱글턴 제거, 테스트 격리 |
| 한국어 추출 | MeCab(2ms) → LLM 폴백 | 속도 + 품질 밸런스 (현행 유지) |
