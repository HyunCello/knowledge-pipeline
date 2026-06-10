# hyuncello_kg 통합 아키텍처

## 레이어 다이어그램

```
┌──────────────────────────────────────────────────┐
│  Hermes Agent                                    │
│  load_memory_provider("hyuncello_kg")            │
│        │                                         │
│        ▼                                         │
│  ┌────────────────────────────────────────────┐ │
│  │  adapter/                                   │ │  ← Layer 1: Hermes 연동
│  │    provider.py   MemoryProvider 구현        │ │
│  │    kg_client.py  GraphStore 구현체          │ │
│  │    sync_turn.py  엔티티 추출 → 삽입        │ │
│  │    prefetch.py   쿼리 prefetch              │ │
│  │    event_bus.py  Write-Behind 큐            │ │
│  │    schemas.py    툴/설정 스키마             │ │
│  └──────────────┬─────────────────────────────┘ │
│                 │ imports                        │
│                 ▼                                │
│  ┌────────────────────────────────────────────┐ │
│  │  core/                                      │ │  ← Layer 2: KG 엔진
│  │    common/    config, api, llm, embed      │ │
│  │    query/     검색 (vector, graph, keyword) │ │
│  │    index/     인덱싱 (full, split, source)  │ │
│  │    ingest/    수집 (notion, linear, slack) │ │
│  │    refine/    정제 (clean, annotate)       │ │
│  │    sync/      동기화 (obsidian)             │ │
│  └──────────────┬─────────────────────────────┘ │
│                 │ implements                     │
│                 ▼                                │
│  ┌────────────────────────────────────────────┐ │
│  │  ports/                                     │ │  ← Layer 3: 인터페이스 계약
│  │    graph_store.py   GraphStore Protocol     │ │
│  │    vector_store.py  VectorStore Protocol    │ │
│  │    text_store.py    TextStore Protocol      │ │
│  └────────────────────────────────────────────┘ │
└──────────────────────────────────────────────────┘

의존성 방향: adapter → core (단방향)
            core → ports (인터페이스 구현)
            adapter → ports (인터페이스 소비)
역방향 금지: core는 adapter를 모름
```

---

## 디렉토리 구조

```
hyuncello_kg/                          # git 리포 루트
│
├── __init__.py                        # register() + 패키지 메타데이터
│                                      #   from .adapter.provider import HyuncelloKGMemoryProvider
│
├── adapter/                           # Hermes MemoryProvider 어댑터
│   ├── __init__.py                    #   from .provider import HyuncelloKGMemoryProvider
│   ├── provider.py                   #   HyuncelloKGMemoryProvider 클래스
│   │                                  #     - initialize / shutdown / lifecycle
│   │                                  #     - handle_tool_call (kg_search, kg_insert, kg_factcheck)
│   │                                  #     - system_prompt_block
│   │                                  #     - on_turn_start / on_session_end
│   ├── kg_client.py                   #   _KGClient + _CircuitBreaker
│   │                                  #     - GraphStore Protocol 구현체
│   │                                  #     - GraphML lazy load + mtime 리로드
│   │                                  #     - search → core.query 위임
│   │                                  #     - insert_entity/relation → direct GraphML 조작
│   │                                  #     - factcheck → graph 순회
│   ├── sync_turn.py                   #   sync_turn 파이프라인
│   │                                  #     - MeCab/Kiwi 형태소 분석
│   │                                  #     - LLM 폴백 엔티티 추출
│   │                                  #     - 품질 게이트 + persist
│   ├── prefetch.py                    #   PrefetchManager
│   │                                  #     - 쿼리 정제 (refine_query)
│   │                                  #     - 멀티쿼리 검색
│   │                                  #     - 결과 포맷팅
│   ├── event_bus.py                   #   Write-Behind 큐
│   └── schemas.py                     #   get_tool_schemas() + get_config_schema()
│
├── core/                              # KG²RAG 엔진
│   ├── __init__.py                    #   로거 설정
│   │
│   ├── common/                        #   공통 유틸리티
│   │   ├── __init__.py                #     from .keyword_extractor import extract_keywords
│   │   ├── config.py                  #     Config dataclass + YAML 로더
│   │   ├── api.py                     #     API 키 로더 (~/.hermes/.env → env → config)
│   │   ├── base_api.py               #     BaseAPIClient (httpx)
│   │   ├── linear_api.py             #     Linear REST 클라이언트
│   │   ├── notion_api.py             #     Notion REST 클라이언트
│   │   ├── slack_api.py              #     Slack REST 클라이언트
│   │   ├── llm.py                    #     LLM 호출 래퍼
│   │   ├── embed_client.py           #     임베딩 클라이언트
│   │   └── keyword_extractor.py       #     Kiwi 키워드 추출
│   │
│   ├── query/                         #   검색 모듈
│   │   ├── __init__.py                #     re-export
│   │   ├── types.py                   #     SearchResult, QueryResult
│   │   ├── triple_query.py           #     삼중 쿼리 오케스트레이터
│   │   ├── graph_search.py           #     그래프 탐색 (networkx)
│   │   ├── vector_search.py          #     벡터 검색 (VDB)
│   │   ├── keyword_search.py         #     FTS5 키워드 검색
│   │   ├── llm_generator.py          #     LLM 키워드/답변 생성
│   │   ├── rrf.py                    #     RRF 결과 병합
│   │   └── evaluate.py               #     평가 유틸
│   │
│   ├── index/                         #   인덱싱 모듈
│   │   ├── __init__.py
│   │   ├── full_index.py             #     전체 인덱싱
│   │   ├── split_index.py           #     분할 인덱싱
│   │   ├── split_books.py            #     책 분할
│   │   ├── slack_index.py            #     Slack 인덱싱
│   │   ├── linear_index.py           #     Linear 인덱싱
│   │   └── notion_index.py           #     Notion 인덱싱
│   │
│   ├── ingest/                        #   수집 모듈
│   │   ├── __init__.py
│   │   ├── base.py                    #     BaseCollector, SourceRecord
│   │   ├── cli.py                     #     typer CLI 엔트리포인트
│   │   ├── orchestrator.py           #     수집 오케스트레이터
│   │   ├── linear_collector.py       #     Linear 수집
│   │   ├── notion_collector.py       #     Notion 수집
│   │   └── slack_collector.py        #     Slack 수집
│   │
│   ├── refine/                        #   정제 모듈
│   │   ├── __init__.py
│   │   ├── loader.py                  #     GraphML 로드/세이브
│   │   ├── annotator.py              #     엔티티 주석
│   │   ├── cleaner.py                #     그래프 정제
│   │   └── stats.py                   #     통계
│   │
│   └── sync/                          #   동기화 모듈
│       ├── __init__.py
│       ├── kg_to_obsidian.py          #     KG→Obsidian 변환
│       ├── moc_generator.py          #     MOC 인덱스 생성
│       └── validator.py               #     산출물 검증
│
├── ports/                             # Protocol 인터페이스 (경계 계약)
│   ├── __init__.py                    #   from .graph_store import GraphStore ...
│   ├── graph_store.py                 #   GraphStore Protocol
│   ├── vector_store.py                #   VectorStore Protocol
│   └── text_store.py                  #   TextStore Protocol
│
├── config/                            # 파이프라인 설정 (런타임 데이터, 코드 아님)
│   ├── base.yaml                      #   경로 설정
│   ├── models.yaml                    #   모델 설정
│   ├── keywords.yaml                  #   Kiwi 사용자사전
│   ├── pipelines/
│   │   ├── graph.yaml
│   │   ├── ingest.yaml
│   │   └── query.yaml
│   └── sources/
│       ├── slack.yaml
│       ├── linear.yaml
│       └── notion.yaml
│
├── tests/                             # 테스트 스위트
│   ├── conftest.py
│   ├── adapter/                       #   adapter 테스트 (신규)
│   │   ├── test_provider.py
│   │   └── test_sync_turn.py
│   ├── core/
│   │   ├── test_common.py
│   │   ├── test_query.py
│   │   ├── test_index.py
│   │   ├── test_ingest.py
│   │   ├── test_ingest_base.py
│   │   ├── test_refine.py
│   │   ├── test_annotator.py
│   │   ├── test_sync.py
│   │   └── test_cross_integration.py
│   └── ports/
│       └── test_protocols.py          #   Protocol 준수 테스트 (신규)
│
├── docs/                              # 문서
│   ├── architecture.md
│   ├── data-flow.md
│   └── PATTERNS.md
│
├── pyproject.toml                     # 빌드 설정
├── .gitignore
├── .env.example
├── README.md
│
└── workspace → ~/.hermes/knowledge-pipeline/workspace/
```

---

## import 맵 (변경 전 → 변경 후)

### adapter → core (4곳)

| 파일 | BEFORE | AFTER |
|------|--------|-------|
| adapter/kg_client.py | `from hyuncello_kg.query.triple_query import triple_query_sync` | `from hyuncello_kg.core.query.triple_query import triple_query_sync` |
| adapter/kg_client.py | `from hyuncello_kg.query.graph_search import invalidate_graph_cache` | `from hyuncello_kg.core.query.graph_search import invalidate_graph_cache` |
| adapter/sync_turn.py | `from hyuncello_kg.common.api import load_llm_credentials` | `from hyuncello_kg.core.common.api import load_llm_credentials` |
| adapter/prefetch.py | `from hyuncello_kg.common.keyword_extractor import extract_keywords` | `from hyuncello_kg.core.common.keyword_extractor import extract_keywords` |

### core 내부 (36파일, 모두 `..` → `...` 로 1단계 깊어짐)

| BEFORE | AFTER |
|--------|-------|
| `from ..common.config import get_config` | `from ...common.config import get_config` |
| `from ..common.api import load_api_key` | `from ...common.api import load_api_key` |
| `from .types import SearchResult` | (불변, 같은 패키지 내) |

### core → adapter

**없음** (역방향 금지, 통합 후에도 유지)

### 테스트

| BEFORE | AFTER |
|--------|-------|
| `from hyuncello_kg.query.triple_query import ...` | `from hyuncello_kg.core.query.triple_query import ...` |
| `from hyuncello_kg.common.config import ...` | `from hyuncello_kg.core.common.config import ...` |

---

## 파일 이동 맵

| FROM (현위치) | TO (통합 후) |
|--------------|-------------|
| `plugins/hyuncello_kg/__init__.py` | `__init__.py` (register만) + `adapter/provider.py` (본체) |
| `plugins/hyuncello_kg/command.py` | `adapter/sync_turn.py` |
| `plugins/hyuncello_kg/query_service.py` | `adapter/prefetch.py` |
| `plugins/hyuncello_kg/event_bus.py` | `adapter/event_bus.py` |
| `plugins/hyuncello_kg/schemas.py` | `adapter/schemas.py` |
| `plugins/hyuncello_kg/ports/` | `ports/` (adapter 아래가 아님 — 레이어 3) |
| `pipeline/hyuncello_kg/common/` | `core/common/` |
| `pipeline/hyuncello_kg/query/` | `core/query/` |
| `pipeline/hyuncello_kg/index/` | `core/index/` |
| `pipeline/hyuncello_kg/ingest/` | `core/ingest/` |
| `pipeline/hyuncello_kg/refine/` | `core/refine/` |
| `pipeline/hyuncello_kg/sync/` | `core/sync/` |
| `pipeline/config/` | `config/` |
| `pipeline/tests/` | `tests/core/` |
| `pipeline/docs/` | `docs/` |
| `pipeline/pyproject.toml` | `pyproject.toml` |

---

## 핵심 설계 결정

### 1. adapter/와 core/의 경계

adapter는 **Hermes에만** 의존. core는 **Hermes를 모름**.

```
adapter/provider.py:
  from .kg_client import _KGClient         # adapter 내부
  from .sync_turn import extract_and_insert # adapter 내부
  from .prefetch import PrefetchManager    # adapter 내부
  from hyuncello_kg.core.query.triple_query import triple_query_sync  # core로 위임
```

core는 순수 KG 엔진. Hermes 없이도 CLI로 독립 실행 가능:
```
$ hyuncello-kg-query "박시형"
$ hyuncello-kg ingest --source slack
```

### 2. ports/가 adapter/ 밖에 있는 이유

ports는 **양쪽이 공유하는 계약**. 
- adapter.kg_client이 GraphStore를 구현
- core.refine.loader가 GraphStore를 소비 (미래)
- 그래서 adapter나 core 어느 쪽에도 종속되지 않는 별도 레이어

### 3. command.py → adapter/sync_turn.py로 이름 변경

"command"는 CQRS의 Command(명령)처럼 보이지만, 실제로는 sync_turn 전용 추출+삽입 파이프라인. 이름이 역할을 정확히 설명하게.

### 4. query_service.py → adapter/prefetch.py로 이름 변경

query_service는 "쿼리 서비스" 같은 포괄적 이름이지만, 실제로는 prefetch 전용. core/query/가 진짜 쿼리 엔진.

### 5. config/ 위치

config/는 런타임 데이터이지만 코드가 아님. 리포 루트에 두어서 core/common/config.py가 `PROJECT_ROOT/config/`를 참조.

---

## common/config.py PROJECT_ROOT 수정

```python
# BEFORE: hyuncello_kg/common/config.py
#   __file__ = knowledge-pipeline/hyuncello_kg/common/config.py
#   parent.parent.parent = knowledge-pipeline/
PROJECT_ROOT = Path(__file__).resolve().parent.parent.parent

# AFTER: hyuncello_kg/core/common/config.py
#   __file__ = plugins/hyuncello_kg/core/common/config.py
#   parent.parent.parent = plugins/hyuncello_kg/  ← 리포 루트
PROJECT_ROOT = Path(__file__).resolve().parent.parent.parent
```

놀랍게도 **불변**. core/common/config.py에서 3단계 위 = 여전히 리포 루트.

---

## refine/loader.py workspace 경로

```python
# BEFORE
workspace = os.path.expanduser("~/.hermes/knowledge-pipeline/workspace")

# AFTER — config 기반
from .common.config import get_config
cfg = get_config()
workspace = cfg.get("workspace_path", 
    str(Path.home() / ".hermes" / "plugins" / "hyuncello_kg" / "workspace"))
```

또는 심볼릭 링크가 있으므로 기존 경로도 동작. 하지만 명시적으로 수정.
