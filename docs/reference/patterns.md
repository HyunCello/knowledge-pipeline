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
