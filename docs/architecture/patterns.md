# 설계 패턴

## IngestPipeline: Chunk→병렬

IngestPipeline이 Chunk를 받아 2개 goroutine으로 동시 처리:

- **VDB goroutine**: 배치(16) 단위 임베딩 → Neo4j/DuckDB vdb upsert
- **KG goroutine**: LLM worker pool(8) → Node/Edge upsert

소스별 분기 없이 단일 파이프라인. "데이터가 쪼개지는 게 싫다" 철학.

## Ingest 소스

지식 그래프는 6개 소스에서 적재된다:

| 소스 | 경로 | source 필드 | 특징 |
|------|------|------------|------|
| Slack | `ingest --source slack` | `slack` | 메타데이터 직삽입 (채널/사용자) |
| Linear | `ingest --source linear` | `linear` | 이슈/코멘트/관계 |
| Notion | `ingest --source notion` | `notion` | 메타데이터만 (본문 추출 안 함) |
| RSS | `ingest --source rss` | `rss` | 피드 적재 |
| Kakao | `ingest --source kakao` | `kakao` | Kakao 적재 |
| Hermes 대화 | `sync_turn` / `alembic` CLI | `hermes` | 매 턴 종료 시 대화 내용에서 LLM 추출 → KG upsert |

- **외부 소스** (Slack/Linear/Notion/RSS/Kakao): API fetch → 청킹 → IngestPipeline 병렬 적재
- **Hermes 대화** (sync_turn/alembic): 매 턴 종료 시 `provider.py`의 `sync_turn()`이 `alembic` CLI를 호출 → LLM 추출 → KG upsert. `source="hermes"`로 마킹 (현재 노드 574개, 엣지 691개).

## LLM 추출: LightRAG 단일 패스

이전 3-Tier NER(GLiNER→Kiwi→MeCab) 파이프라인은 제거되었다. 현재는 LLM 기반 단일 패스 추출을 사용한다.

```
Chunk → LLMExtractor.ExtractEntitiesAndRelations(text)
       ↓ chunk당 LLM 1회 호출 (GLM-5.2-Instant)
       ↓ JSON: { entities: [...], relations: [...] }
       ↓ 엔티티+관계 동시 추출
       → Node/Edge upsert
```

- **엔진**: GLM-5.2-Instant (OpenAI 호환 `/v1/chat/completions`)
- **출력**: JSON (`entities` 배열 + `relations` 배열)
- **Gleaning**: `--gleaning` 플래그(최대 3)로 같은 텍스트 재추출 → 새 결과만 머지 (dedup by name, case-insensitive)
- **엔티티 타입**: person, organization, location, event, concept, method, content, artifact, other
- **다국어**: 입력 텍스트와 동일한 언어로 description 작성

**삭제된 legacy 파일**: `gliner.go`, `kiwi.go`, `mecab.go`, `pipeline.go`, `relation_extract.go`, `dual.go` + 관련 테스트 6개. `ner/` 디렉토리는 코드에 남아있지만 사용 안 함.

## RRF: 4-way 병렬 검색

graph + keyword + vector + community 4경로를 goroutine으로 병렬 실행 후 RRF 병합.

- RRF 공식: `weight / (k + rank + 1)` (k=60)
- 가중치: graph=0.4, vector=0.4, keyword=0.2
- doc_id 기준 중복 제거 + 점수 누적
- 2-hop 결과는 0.7x 가중치 (1-hop보다 낮게)

## SearchStore: 백엔드 추상화

`query` 패키지가 `*store.DuckDBGraphStore` 타입 단언으로 `QueryRows()`, `DB()`를 직접 참조하던 것을 `SearchStore` 인터페이스로 추상화. DuckDB/Neo4j 양쪽 구현 가능.

```go
type SearchStore interface {
    GraphStore
    SearchNodesByKeywords(keywords []string, topK int) ([]NodeMatch, error)
    GetNodeEdges(nodeID string, topK int) ([]EdgeMatch, error)
    GetNodeDescByID(nodeID string) (string, error)
    SearchNodesByKeywords2Hop(keywords []string, topK int) ([]Hop2Match, error)
    SearchVDBByKeywords(keywords []string, topK int) ([]VDBMatch, error)
    // ... community 관련 메서드
}
```

- `DuckDBGraphStore`와 `Neo4jGraphStore` 모두 `SearchStore`를 구현 (컴파일 타임 단언)
- `NodeMatch.Score` / `VDBMatch.Score`: Neo4j fulltext의 경우 Lucene BM25 score, DuckDB의 경우 0 (Go fallback)

## Fulltext BM25: Neo4j Lucene

이전 `CONTAINS` 풀스캔(73K 노드) + Go BM25 계산(0.xx 대 의미 없는 값)에서 Neo4j Lucene Fulltext 인덱스로 전환.

- **인덱스**:
  - `entity_fts` ON `(e:Entity)` `[e.id, e.description, e.type, e.aliases]`
  - `chunk_fts` ON `(c:Chunk)` `[c.content]`
- **쿼리**: `CALL db.index.fulltext.queryNodes('entity_fts', $query) YIELD node, score`
- **score**: native BM25 (7.2, 10.8 등 정확값)
- **적용 범위**: keyword search, graph search, 2-hop search, community search 전부 fulltext로 전환
- **Go 코드**: `bm25Score` 함수, `isCJK` 함수, `bm25K1`/`bm25B` 상수 삭제. `keyword_search.go` 142줄 → 120줄.
- **DuckDB 호환성**: DuckDB는 여전히 Go BM25 fallback 사용 (Score=0이면 fallback)

## Neo4j / DuckDB: 자동 분기

`config.yaml`의 `neo4j.uri` 설정 여부로 스토어를 자동 분기 (`cmd/hyuncello-kg/stores.go`).

```
openStores(cfg)
  ├─ cfg.Neo4j.URI != "" → openNeo4jStores()  (primary)
  └─ else                → openDuckDBStores() (fallback)
```

- **Neo4j**: ACID 트랜잭션, 멀티 에이전트 동시 쓰기 지원, Lucene fulltext, HNSW vector
- **DuckDB**: 단일 파일, 단일 쓰기 잠금, persistent, SQL 쿼리 가능, Go BM25 fallback

## Neo4j 데이터 저장: bind mount

이전 Docker named volume(`neo4j-kg-data`)에서 로컬 폴더 bind mount로 전환.

```
~/.hermes/plugins/hyuncello_kg/workspace/neo4j-data  (호스트)
       ↓ bind mount
/data  (컨테이너 내부)
```

- **백업**: Time Machine이 로컬 폴더를 자동 백업 (Docker volume은 백업에서 제외되는 경우 많음)
- **검사**: `ls`/`du`로 로컬 폴더를 바로 확인 가능 (Docker volume은 `docker volume inspect` 필요)
- **영속성**: `docker volume prune`에 데이터가 날아가지 않음
- **이식성**: 폴더 복사로 다른 머신으로 이동 가능
- **현재 규모**: 1.6GB (73K nodes, 305K edges, 23K VDB chunks)

## DuckDB: INSERT OR REPLACE

go-duckdb 바인딩 버그 회피를 위해 `INSERT OR REPLACE` 기반 upsert 사용.
실패 시 최대 3회 재시도 (지수 백오프).

## Neo4j: UNWIND 배치 쓰기

`migrate` 명령어와 배치 ingest에서 `UNWIND $batch AS row` Cypher로 대량 삽입.
기본 배치 크기 500. 임베딩은 API 재호출 없이 DuckDB에서 직접 복사 (마이그레이션 시 API 호출 0회).

## 커뮤니티: Louvain (Go 메모리)

현재 Louvain 알고리즘을 순수 Go로 메모리에서 구현 (`community.go`).
Neo4j GDS 플러그인으로 대체가 TODO.

- `LoadGraphFromStore` → 전체 엣지 로드 → Go 메모리에서 Louvain 실행
- 결과를 `:Community`/`:HAS_MEMBER`로 저장
- LLM으로 커뮤니티 리포트 생성 (배치, 동시성 지원)

## group_id 네임스페이스 (에이전트별 그래프 분리)

여러 AI 에이전트가 같은 Neo4j 인스턴스를 공유하되, 각 에이전트는 자신의 `group_id`로 필터링된 지식만 조회/수정한다. Graphiti의 group_id 패턴을 차용했다.

```
[에이전트 A: group_id="agent-claude"]     [에이전트 B: group_id="default"]
        ↓                                          ↓
   create_node(group_id="agent-claude")       create_node(group_id="default")
        ↓                                          ↓
   ┌───────────── Neo4j (공유) ─────────────┐
   │  Entity {id:..., group_id:"agent-claude"}  │
   │  Entity {id:..., group_id:"default"}       │
   │  모든 Cypher: AND e.group_id = $group_id   │
   └─────────────────────────────────────────┘
        ↓                                          ↓
   search(group_id="agent-claude")            search(group_id="default")
   → 자신 그룹만 조회                          → 자신 그룹만 조회
```

### 구현

- **`Node.GroupID` 필드**: 기본 `"default"`. Neo4j에만 저장, DuckDB fallback에서는 무시 (공유 지식)
- **`Neo4jGraphStore.GroupID`**: 스토어 레벨 네임스페이스. `groupIDOrDefault()` 헬퍼로 빈 값 정규화
- **`ensureSchema` 마이그레이션**: 기존 Entity 노드에 `SET e.group_id = 'default'` (group_id가 없는 경우)
- **모든 Cypher 쿼리에 필터**: `GetNodeByDescription`, `ResolveNodeID`, `Search1Hop`/`Search2Hop`, `SearchNodesByKeywords`, `GetNodeEdges`, `SearchCommunities` 전부 `AND e.group_id = $group_id`
- **`nodeProps`/`nodeFromProps`**: group_id 포함하여 직렬화/역직렬화
- **MCP 도구**: 8개 전부 `group_id` 파라미터 추가 (옵션, 기본 `"default"`)
- **`withGroupID(gs, groupID)` 헬퍼**: MCP 핸들러에서 `Neo4jGraphStore.GroupID`를 일시적으로 설정하고 `defer`로 복원. MCP 서버는 단일 goroutine에서 처리되므로 스레드 안전. DuckDB 백엔드인 경우 아무 작업도 수행하지 않음

### 검증

`agent-claude` 그룹에서 `create_node` → `default` 그룹에서 `search` 시 해당 노드가 보이지 않음을 확인.

## Temporal 기능 (시간적 유효성 추적)

엣지의 시간적 유효성을 추적하여 팩트 변경 시 이전 엣지를 무효화하고 새 엣지를 생성한다. Graphiti의 bi-temporal 패턴을 차용했다.

```
[팩트 A: "X works_at Y" (2020~2023)]
  엣지: valid_from="2020-01-01", valid_to=""

[팩트 변경: "X works_at Z" (2023~현재)]
  ↓ UpsertEdge(X, Z, works_at)
  1. 기존 엣지 (X→Y, works_at)의 valid_to를 현재 시간으로 설정 (무효화)
  2. 새 엣지 (X→Z, works_at) MERGE, valid_from=현재 시간

[검색: "X의 직장"]
  ↓ Search1Hop(X) with temporal filter
  WHERE (r.valid_to IS NULL OR r.valid_to = '' OR r.valid_to > $now)
  → 현재 유효한 엣지만 반환 (X→Z, works_at)
  → 무효화된 엣지 (X→Y)는 제외 (include_historical=false)
```

### 구현

- **`UpsertEdge`**: 같은 `source_id + target_id + relation`을 가진 기존 엣지 중 `valid_to`가 비어있거나 NULL인(현재 유효한) 엣지의 `valid_to`를 현재 시간으로 설정 (무효화) 후 새 엣지 MERGE. 새 엣지의 `valid_from`이 비어있으면 현재 시간으로 설정. 무효화 실패는 non-fatal (경고 로그, 새 엣지 생성은 계속)
- **`Search1Hop`/`Search2Hop`**: `WHERE (r.valid_to IS NULL OR r.valid_to = '' OR r.valid_to > $now)` temporal 필터 추가. 2-hop은 두 홉 모두 필터
- **`GetNodeEdges`/`SearchNodesByKeywords2Hop`**: temporal 필터 추가
- **MCP 도구**: `search`, `hop`에 `include_historical` boolean 파라미터 추가 (기본 false = 현재 유효한 것만)

### 참고

- `$now`는 `time.Now().UTC().Format(time.RFC3339)` (ISO 8601)
- DuckDB fallback은 temporal 필터 미적용 (공유 지식, 시간 태그만 있고 자동 무효화 없음)

## Context Templates (get_context 포맷)

`get_context` 도구의 출력 포맷을 클라이언트별로 커스터마이징. Zep의 Context Templates 패턴을 차용했다.

| 포맷 | 설명 | 용도 |
|------|------|------|
| `default` | `## Knowledge Graph Context` + `### Search Results` + `### Related Entities` | 일반 대화 (기존 동작) |
| `compact` | 한 줄 요약. 각 결과를 한 줄로. 엔티티만 | 토큰 절약, 간결한 컨텍스트 |
| `json` | JSON 구조. `{"query":"...","results":[...],"related":[...]}` | 프로그래밍 접근, 후처리 |
| `detailed` | 전체 내용. truncate 없음. 1-hop 관계 전체 | 상세 분석, 디버깅 |

### 구현

- `get_context` 도구에 `format` string 파라미터 추가 (기본 `"default"`)
- `formatGetContext` → `formatGetContextDefault`/`formatGetContextCompact`/`formatGetContextJSON`/`formatGetContextDetailed` 4개 함수로 분리
- `compact`: 각 결과를 80자 truncate, 관계는 `Source → Target (relation)` 한 줄
- `json`: `contextBlock` 구조체 (Query, Results, Related) → `json.Marshal`
- `detailed`: 결과 내용 truncate 없음, 관계 description 전체 출력

## 다중 에이전트 지원 패턴 (조사 기반)

`multi-agent-knowledge-memory-services-survey.md`의 11개 서비스 비교 분석을 기반으로, 다중 에이전트 지원 패턴을 정리한다.

### 패턴 비교

| 패턴 | 구현 서비스 | 동작 방식 | 우리의 채택 |
|------|------------|----------|------------|
| **group_id 네임스페이스** | Zep/Graphiti, Memary | 그래프 DB에 group_id 필드로 에이전트별 네임스페이스 분리 | ✅ 채택 (T28) |
| **user_id/agent_id 스코핑** | Mem0 | user_id / agent_id / app_id / run_id로 메모리 스코핑 | ⚠️ group_id로 단순화 |
| **Shared Memory Blocks** | Letta | 하나의 메모리 블록을 여러 에이전트에 동시 attach | ❌ 미채택 (외부 지식 그래프 모델) |
| **자동 Context Block 조립** | Zep | `get_user_context()` 호출 시 자동 검색 + 조립 | ✅ 부분 채택 (`get_context` 도구) |
| **Context Templates** | Zep | Jinja-like 템플릿으로 컨텍스트 형식 제어 | ✅ 채택 (T30, 단순화된 4포맷) |
| **bi-temporal fact management** | Zep/Graphiti | 팩트의 시간적 유효성(valid_at~invalid_at) 추적 | ✅ 채택 (T29) |
| **Multi Graphs** | Memary | FalkorDB graph ID로 에이전트별 그래프 분리 | ⚠️ 단일 DB + group_id로 대체 |

### Zep/Graphiti (가장 참고한 서비스)

- **group_id 네임스페이스**: 그래프 DB에 group_id로 에이전트별 그래프 분리 → 우리의 T28 기반
- **bi-temporal context graph**: 팩트의 시간적 유효성(valid_at~invalid_at) 추적, 변경 시 이전 팩트 무효화(삭제 아님) → 우리의 T29 기반
- **Context Block 자동 조립**: `get_user_context()` 한 호출로 prefetch + 조립 + 주입 → 우리의 `get_context` 도구 기반
- **Context Templates**: 커스텀 템플릿으로 조립 형식 제어 (`%{user_summary}`, `%{edges limit=10}`) → 우리의 T30 기반 (Jinja 대신 4개 고정 포맷)
- **Episode 기반 provenance**: 모든 팩트의 출처 추적 → 향후 검토

### Mem0

- **user_id/agent_id/app_id/run_id 스코핑**: 여러 에이전트가 같은 Mem0 계정 공유 → 우리는 group_id로 단순화 (단일 네임스페이스 식별자)
- **MCP 클라우드 서버 + `npx mcp-add` 한 줄 설치**: 다중 클라이언트 동시 설정 → 향후 검토
- **시간 인식 검색(temporal reasoning)**: 시간에 따른 메모리 변화 추적 → T29로 부분 채택

### Letta

- **Shared Memory Blocks**: 하나의 메모리 블록을 여러 에이전트에 동시 attach → 미채택 (우리는 외부 지식 그래프 모델, 에이전트 내부 상태가 아님)
- **Core Memory vs Archival Memory 계층화**: 중요도에 따른 컨텍스트 관리 → 향후 검토
- **에이전트가 자신의 메모리를 도구로 수정**: create_node/create_edge/add_observation 도구로 부분 채택

### 우리의 차별점

- **풍부한 사전 구축 KG**: 73K nodes/305K edges/23K VDB chunks는 대부분의 서비스가 "에이전트가 대화에서 자동 구축"하는 것과 달리, 사전 큐레이션된 풍부한 지식
- **의미적 도구**: raw Cypher가 아닌 search/get_node/hop/get_context 등 LLM 친화적 도구
- **stdio + HTTP 듀얼 transport**: 이미 지원 (Neo4j Labs MCP와 동일)
- **Hermes prefetch**: 이미 구현된 자동 주입 패턴 (다른 에이전트로 확장이 과제)
