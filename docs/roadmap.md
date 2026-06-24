# 로드맵

## 완료

### 기반 구조
- ✅ Go 전면 재작성 (Python 모노리식 → Go 코어 + Python provider)
- ✅ IngestPipeline: Chunk→KG+VDB 병렬 쓰기
- ✅ 3-way RRF 쿼리 (graph+keyword+vector) → 4-way (community 추가)
- ✅ reindex 패키지 완전 삭제 (IngestPipeline이 병렬 쓰기로 대체)
- ✅ ResolveNodeID 3단계 (UUID→정확 description→부분 ILIKE)
- ✅ get-node --json 플래그 + description 검색
- ✅ nodeDescCache N+1 쿼리 해결
- ✅ provider.py Python 3.10 호환 + prefetch/alembic/kg_insert 실구현
- ✅ Slack ingest (메타데이터 직삽입)
- ✅ Linear ingest (이슈/코멘트/관계)
- ✅ Notion ingest (메타데이터만)
- ✅ RSS ingest (피드 적재)
- ✅ Kakao ingest
- ✅ Hermes 대화 sync_turn ingest (alembic) — 매 턴 종료 시 대화 내용에서 엔티티+관계 추출 → KG upsert (`source="hermes"`, 노드 574/엣지 691)

### P0~P7 (2026-06-20 개편 → 완료)

#### P0: 관계(엣지) 추출 ✅
- [x] LLM 트리플 추출 (LightRAG 단일 패스 — 엔티티+관계 동시 추출)
- [x] `IngestPipeline.extractAndUpsertKG()`에서 노드+엣지 동시 upsert
- [x] 엣지 일치성 검증 (source/target이 노드에 존재하는지)
- [x] `ingest/extractor_adapter.go` — extract.Extractor → ingest.Extractor 어댑터
- [x] `ResolveNodeID`에 exact ID match 추가 (non-UUID ID 지원)
- [x] config에 LLM 섹션 추가 (api_base, model, api_key)
- [x] alembic 명령어에 관계 추출 + 엣지 upsert 추가

#### P1: Multi-hop 검색 ✅
- [x] `graph_search.go`에 `graphSearch2Hop(keywords, topK)` 추가
- [x] Neo4j: 단일 Cypher로 2-hop 순회 / DuckDB: self-join 2-hop 쿼리
- [x] `hop` CLI에 `--depth` 플래그 (1 또는 2)
- [x] `query` CLI에 `--depth` 플래그 추가
- [x] `QueryPipeline.GraphDepth` 필드 + `SetGraphDepth()` 메서드
- [x] `GraphSearchWithDepth()` — 1-hop + 2-hop 결과 merge
- [x] `Search2Hop()` — store 레벨 2-hop 순회
- [x] 2-hop 결과는 0.7x 가중치 (1-hop보다 낮게)

#### P2: Community Detection + Reports ✅
- [x] Louvain 알고리즘 순수 Go 구현 (`community.go`)
- [x] Neo4j: `:Community`/`:HAS_MEMBER` 노드/관계 / DuckDB: `communities` 테이블
- [x] `community detect` CLI 명령어
- [x] `community list` / `community show` CLI 명령어
- [x] `query --mode community` 추가
- [x] `QueryPipeline`에 community search 병렬 통합
- [x] 커뮤니티 리포트 LLM 생성 — `community_report.go`, `community report` CLI, 배치/동시성 지원

#### P3: Reranker ✅
- [x] `internal/query/reranker.go` — LLM 기반 재평가
- [x] `QueryPipeline.Search()` RRF 후 reranker 호출
- [x] `--rerank` 플래그 (기본 off)
- [x] Reranker struct + SetReranker 메서드
- [x] LLM 실패 시 RRF 순서 유지 (graceful fallback)
- [x] 선형 감소 score 재할당 (1.0, 0.9, 0.8, ...)

#### P4: 토큰 예산 관리 ✅
- [x] `internal/query/budget.go` — tiktoken-go (cl100k_base) 토큰 카운트
- [x] `maxTokens` 파라미터 + 엔티티/관계/총 예산 분리 (30%/20%/50%)
- [x] `--max-tokens` CLI 플래그 (0=기본 32768, -1=비활성)
- [x] TrimResults — 예산 초과 시 결과 잘라내기, 개별 결과 truncate
- [x] ApplyBudget — QueryResult에 토큰 예산 적용
- [x] BudgetInfo — 토큰 사용량 리포트
- [x] tiktoken 초기화 실패 시 len/4 fallback

#### P5: Gleaning 루프 ✅
- [x] `llm_extract.go`에 `MaxGleaning` 파라미터 (기본 0=비활성, 최대 3)
- [x] 반복 추출 → 새 결과만 머지 (dedup by name/relation key, case-insensitive)
- [x] `--gleaning` CLI 플래그
- [x] 조기 종료 (새 결과 없으면 break)

#### P6: YAML 템플릿 시스템 ✅
- [x] `templates/` 디렉토리: slack.yaml, linear.yaml, notion.yaml, kakao.yaml
- [x] Go에서 yaml.v3 로드, config에서 경로 지정
- [x] `internal/ingest/template.go` — SourceTemplate, TemplateRegistry, LoadTemplates, DefaultTemplates
- [x] `--template-dir` CLI 플래그, `HYKG_TEMPLATES_DIR` env var
- [x] 디렉토리 없으면 DefaultTemplates fallback (graceful)

#### P7: MCP 서버 ✅
- [x] `cmd/hyuncello-kg/mcp.go` — mark3labs/mcp-go v0.55.0
- [x] 도구: search, get_node, hop, stats
- [x] stdio transport
- [x] `hyuncello-kg mcp` 서브명령어
- [x] initialize + tools/list 핸드셰이크 검증 완료
- [x] HTTP transport (Streamable HTTP, MCP 2025-03-26) — `--transport http --addr :9100`
- [x] launchd 서비스 (`com.hyuncello.kg-mcp`, `127.0.0.1:9100`, `KeepAlive=true`, `RunAtLoad=true`)
- [x] cloudflared 터널 (`kg-mcp.hyuncello.com` → `localhost:9100`)

### Neo4j 마이그레이션 + LLM 추출 전환 (2026-06-24)

- ✅ Neo4j 5 스토어 구현 (`neo4j_graph.go`, `neo4j_vector.go`, `neo4j_search.go`)
- ✅ DuckDB → Neo4j 마이그레이션 도구 (`migrate` 명령어, ~30초, API 호출 0회, 임베딩 직접 복사)
- ✅ Lucene Fulltext BM25 검색 (`entity_fts`, `chunk_fts`) — CONTAINS 풀스캔 + Go BM25 대체
- ✅ HNSW Vector 인덱스 (1024dim, cosine)
- ✅ SearchStore 인터페이스 추상화 (DuckDB/Neo4j 양쪽 구현)
- ✅ LLM 추출 전환 (3-Tier NER 제거 → GLM-5.2-Instant LightRAG 단일 패스)
- ✅ legacy NER 파일 삭제 (gliner.go, kiwi.go, mecab.go, pipeline.go, relation_extract.go, dual.go + 테스트 6개)
- ✅ `extract` 명령어 `--mode pipeline/mecab` 분기 제거 → LLM만 사용
- ✅ `alembic` 명령어 NER → LLMExtractor 재작성
- ✅ RSS ingest 추가 (`rss_ingest.go`, `rss_client.go`, `rss_mapper.go`)
- ✅ Neo4j ACID 트랜잭션으로 멀티 에이전트 동시 쓰기 지원
- ✅ Neo4j bind mount 전환 — Docker named volume `neo4j-kg-data` → 로컬 폴더 `workspace/neo4j-data` (백업/검사/영속성/이식성 개선, 1.6GB)

### 다중 에이전트 지원 + Temporal + Context Templates (2026-06-24, 조사 기반)

`multi-agent-knowledge-memory-services-survey.md`의 11개 서비스 비교 분석을 기반으로, Zep/Graphiti의 핵심 패턴 3가지를 채택했다.

- ✅ **group_id 네임스페이스** (T28) — 에이전트별 그래프 분리. `Node.GroupID` 필드, `Neo4jGraphStore.GroupID`/`groupIDOrDefault()`, 모든 Cypher에 `AND e.group_id = $group_id` 필터, `ensureSchema` 마이그레이션 (`SET e.group_id = 'default'`), MCP 도구 8개 전부 `group_id` 파라미터 추가, `withGroupID()` 헬퍼 (일시적 설정 + defer 복원). Graphiti group_id 패턴 차용. 검증: `agent-claude` 그룹에서 create_node → `default` 그룹에서 search 시 안 보임
- ✅ **Temporal 기능** (T29) — valid_at/invalid_at 추적. `UpsertEdge`에서 같은 source+target+relation 기존 엣지 `valid_to` 무효화 후 새 엣지 MERGE, `Search1Hop`/`Search2Hop`/`GetNodeEdges`/`SearchNodesByKeywords2Hop`에 temporal 필터 (`WHERE r.valid_to IS NULL OR r.valid_to = '' OR r.valid_to > $now`), MCP `search`/`hop`에 `include_historical` 파라미터 추가. Graphiti bi-temporal 패턴 차용
- ✅ **Context Templates** (T30) — `get_context` 도구에 `format` 파라미터 추가 (default/compact/json/detailed), `formatGetContext` → 4개 함수 분리 (`formatGetContextDefault`/`Compact`/`JSON`/`Detailed`). Zep Context Templates 패턴 차용. 검증: compact, json 포맷 실제 MCP 호출로 확인

## TODO (2026-06-24 신규)

### Neo4j native fulltext 검증
- ⏳ 한국어 CJK analyzer 적용 검토 (현재 기본 Lucene analyzer)
- ⏳ `entity_fts`/`chunk_fts` 인덱스에 한국어 토크나이저 설정
- ⏳ 기존 Go BM25 fallback과 품질 비교

### 하이브리드 단일 Cypher UNION
- ⏳ Go RRF 병합(~500줄) → Cypher UNION으로 대체 (~100줄 예상)
- ⏳ graph + keyword + vector 결과를 단일 Cypher 쿼리로 UNION
- ⏳ Go 코드 축소, Neo4j 단일 쿼리 최적화

### 배치 ingest 병렬화
- ⏳ LLM 병렬 호출 (GLM-5.2-Instant, worker pool 튜닝)
- ⏳ Neo4j 동시 쓰기 (ACID 트랜잭션 활용)
- ⏳ 현재 worker pool 8 → 동시성 증가 검토

### 재수집
- ⏳ GLM-5.2 (Instant 아닌 풀 모델)로 재추출
- ⏳ 한국어 프롬프트 개선
- ⏳ Linear/Notion 본문 추출 (현재 메타데이터만)

### RSS 실제 수집
- ⏳ Engineering Blogs OPML 가져오기
- ⏳ awesome-devblog YAML 기반 피드 목록
- ⏳ 주기적 수집 스케줄링

### JSON parse retry 로직
- ⏳ GLM-5.2-Instant JSON 포맷 오류 시 재시도
- ⏳ 프롬프트에 JSON 형식 강조 추가
- ⏳ 부분 JSON 복구 로직

### Neo4j GDS 커뮤니티 감지
- ⏳ 현재 Go 메모리 Louvain → Neo4j GDS(Graph Data Science) 플러그인으로 대체
- ⏳ 대규모 그래프(73K 노드)에서 성능 개선
- ⏳ GDS Louvain/Leiden 알고리즘 활용

### 기존 TODO (유지)
- ⏳ 별칭 정규화 확장: AROBOT↔AeiROBOT 등 변형 자동 매핑
- ⏳ VDB 청크 품질 개선: Slack 97% 과대 점유 구조 개선

## 조사 기반 향후 방향성 (2026-06-24)

`multi-agent-knowledge-memory-services-survey.md`의 11개 서비스 비교 분석에서 도출된 향후 방향성.

### 단기 (즉시 적용 가능)

- ⏳ **include_historical 파라미터 실제 동작 구현**: 현재 `search`/`hop`의 `include_historical` 파라미터는 받지만 temporal 필터는 항상 적용됨. `true`일 때 temporal 필터를 제거하는 로직 추가 필요 (T40)
- ⏳ **group_id 기반 접근 제어**: 에이전트별 권한 분리. 현재는 group_id로 필터링만 하고 권한 제어는 없음 (T41)
- ⏳ **MCP 도구 설명 최적화**: search/get_context 도구 설명에 "대화 시작 시 항상 먼저 호출" 명시 → Claude Desktop/Cursor에서 자동 호출 유도
- ⏳ **클라이언트별 설정 가이드 보완**: Claude Desktop, Cursor, VS Code용 MCP 설정 JSON 템플릿 제공 (현재 `docs/mcp-client-setup.md`에 있으나 지속 업데이트)

### 중기

- ⏳ **Zep 스타일 자동 Context Block**: `get_context` 도구를 더 지능화 — 최근 메시지 기반 자동 relevance detection, semantic + full-text + BFS 결합 검색, P95 < 200ms 목표
- ⏳ **HTTP transport 클라우드 배포**: AWS ECS / Azure Container Apps 배포 (Neo4j Labs MCP 클라우드 배포 가이드 참고)
- ⏳ **Episode 기반 provenance**: 모든 팩트의 출처 추적 (Graphiti 패턴). 현재는 `source` 필드만 있고 상세 provenance 추적 없음
- ⏳ **Mem0 스타일 MCP 클라우드 서버 + 한 줄 설치**: `npx mcp-add` 패턴으로 다중 클라이언트 동시 설정 간소화

### 장기

- ⏳ **Letta 스타일 Core Memory vs Archival Memory 계층화**: 중요도에 따른 컨텍스트 관리. 핵심 지식은 항상 컨텍스트에, 부가 지식은 검색 시에만
- ⏳ **Zep 스타일 Jinja-like Context Templates**: 현재 4개 고정 포맷(default/compact/json/detailed)에서 사용자 정의 템플릿으로 확장 (`%{edges limit=10}`, `%{entities limit=5}` 등)
- ⏳ **Mem0 스타일 시간 인식 검색 강화**: "2023년에 X가 Y에서 일했다" 같은 시점 기반 질의. 현재 temporal 필터는 현재 유효한 것만 반환하지만, 특정 시점의 유효한 팩트 조회 기능 추가
- ⏳ **다중 에이전트 협업 패턴**: 여러 에이전트가 같은 group_id를 공유하여 협업, 또는 다른 group_id 간 선택적 지식 공유 (Letta Shared Blocks + Graphiti group_id 결합)
