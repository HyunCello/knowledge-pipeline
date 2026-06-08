# KG²RAG 아키텍처

## 프로젝트 구조

```
~/kg2rag/                              # 프로젝트 루트
├── config.yaml                        # 중앙 설정 (모든 경로/모델/파라미터)
├── pyproject.toml                     # 의존성 + CLI 진입점
├── .env.example                       # API 키 템플릿
│
├── kg2rag/                            # Python 패키지
│   ├── __init__.py                    # 로거 설정
│   ├── config.py                      # 설정 로더 (config.yaml + .env 병합 → dataclass)
│   │
│   ├── collector/                     # Layer 1: 데이터 수집
│   │   ├── base.py                    #   BaseCollector 인터페이스
│   │   └── slack_collector.py         #   Slack → MD (증분, 스레드 병합, User Token)
│   │
│   ├── indexer/                       # Layer 2: LightRAG 인덱싱
│   │   (full_index, split_index 등 — 기존 스크립트 이관 예정)
│   │
│   ├── graph/                         # Layer 3: KG 조작
│   │   ├── loader.py                  #   GraphML 로더 + degree 계산 + N-hop
│   │   ├── cleaner.py                 #   노이즈 제거 + 중복 병합 (1/2차 통합)
│   │   └── stats.py                   #   degree 분포, 타입별 통계
│   │
│   ├── sync/                          # Layer 4: Obsidian 동기화
│   │   ├── kg_to_obsidian.py          #   GraphML → e/ flat MD (degree≥3)
│   │   ├── moc_generator.py           #   MOC 허브 자동 생성 (Dataview)
│   │   └── validator.py               #   frontmatter 일관성 검증
│   │
│   ├── query/                         # Layer 5: 검색/쿼리
│   │   └── triple_query.py            #   벡터+KG+FTS5 → RRF → LLM (전체 파이프라인)
│   │
│   └── utils/                         # 공통 유틸
│       ├── api.py                      #   API 키 로더 (.env → config.yaml → env)
│       ├── embed_client.py             #   KURE-v1 임베딩 클라이언트
│       └── slack_api.py                #   Slack Web API 래퍼
│
├── data/                              # 런타임 데이터 (git 추적 안 함)
│   └── *_state.json                   #   수집 상태 (채널별 마지막 ts)
│
├── scripts/                           # CLI 실행 스크립트 (작성 예정)
├── tests/                             # 테스트 (작성 예정)
└── docs/                              # 문서 (작성 예정)
```

## 5-Layer 데이터 흐름

```
┌──────────────────────────────────────────────────────────────────────┐
│  Layer 1: Raw Sources                                               │
│  wiki/sources/{slack,linear,notion}/                                │
│  SlackCollector → channel/thread MD                                 │
└────────────────────────────┬─────────────────────────────────────────┘
                             │
┌────────────────────────────▼─────────────────────────────────────────┐
│  Layer 2: LightRAG Indexing                                         │
│  ~/.hermes/lightrag_workspace/                                      │
│  GraphML + VDB (entities/relationships/chunks) + FTS5               │
└────────────────────────────┬─────────────────────────────────────────┘
                             │
┌────────────────────────────▼─────────────────────────────────────────┐
│  Layer 3: Cleaned KG (graph.cleaner)                                │
│  graph_chunk_entity_relation_clean2.graphml                         │
│  2,391 nodes / 4,194 edges                                          │
│  ├── 노이즈 제거 (filename, status_value, filepath, hex, number)    │
│  ├── 소문자 기준 중복 병합                                            │
│  └── 의미적 수동 병합 (김유현 분신, ALICE DAIM 변종 등)              │
└────────────────────────────┬─────────────────────────────────────────┘
                             │
┌────────────────────────────▼─────────────────────────────────────────┐
│  Layer 4: Obsidian Notes (graph→e/ + MOC)                           │
│  wiki/e/ — 586 flat MD (degree ≥ 3)                                 │
│  wiki/_moc/ — 5 hub notes (Dataview 쿼리 내장)                      │
│  wiki/sources/ — raw 수집 데이터                                      │
│  wiki/analyses/ — 89 분석 리포트                                     │
└────────────────────────────┬─────────────────────────────────────────┘
                             │
┌────────────────────────────▼─────────────────────────────────────────┐
│  Layer 5: Triple Query (벡터+KG+FTS5 → RRF → LLM)                  │
│  triple_query.py                                                    │
│  ├── vector_search: KURE-v1 코사인 → VDB 청크 검색                  │
│  ├── graph_search: NetworkX N-hop → 엔티티+관계 추출                 │
│  ├── keyword_search: FTS5 → 키워드 정확 매칭                        │
│  ├── rrf_merge: 3개 순위 리스트 → RRF 병합                          │
│  └── generate_answer: 컨텍스트 → GLM-5.1 응답                        │
└──────────────────────────────────────────────────────────────────────┘
```

## 모듈 의존성

```
config.py ←── 모든 모듈 (설정값)
    │
    ├── utils/api.py ←── utils/embed_client.py, query/triple_query.py
    ├── utils/slack_api.py ←── collector/slack_collector.py
    │
    ├── graph/loader.py ←── graph/stats.py, graph/cleaner.py, sync/*.py, query/triple_query.py
    ├── graph/cleaner.py ←── graph/loader.py
    │
    └── query/triple_query.py ←── config.py, utils/api.py, graph/loader.py
```

## 이전 대비 개선점

| 이전 | 이후 |
|------|------|
| 설정 각 파일에 하드코딩 | `config.yaml` 중앙 집중 |
| API 키 파싱 5번 복붙 | `utils/api.py` 단일 진입 |
| /tmp에 스크립트 흩어짐 | `~/kg2rag/` 패키지화 |
| 단일 파일에 몰아넣기 | 5-Layer 모듈 분리 |
| 상태 파일 없음 | `data/*_state.json` 증분 관리 |
| import 경로 암시적 | 패키지 구조로 명시적 |
