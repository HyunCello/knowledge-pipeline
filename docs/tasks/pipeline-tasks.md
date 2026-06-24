# 파이프라인 작업 관리

## 완료

| ID | 작업 | 상태 |
|----|------|------|
| T1 | Obsidian 제거 (Go 전환) | ✅ 완료 |
| T2 | IngestPipeline 병렬 쓰기 (Chunk→KG+VDB) | ✅ 완료 |
| T3 | Linear ingest (이슈/코멘트/관계) | ✅ 완료 |
| T4 | Notion ingest (메타데이터) | ✅ 완료 |
| T5 | Slack ingest (메타데이터 직삽입) | ✅ 완료 |
| T6 | 3-way RRF 쿼리 파이프라인 | ✅ 완료 |
| T7 | provider.py 기능 완성 (kg_insert/prefetch/alembic) | ✅ 완료 |
| T8 | MeCab 화이트리스트 (NNP/NNG/SL) | ✅ 완료 (legacy — NER 제거됨) |
| T9 | reindex 패키지 삭제 | ✅ 완료 |
| T10 | ResolveNodeID 3단계 + get-node --json | ✅ 완료 |
| T11 | 관계(엣지) 추출 (P0) | ✅ 완료 — LLM LightRAG 단일 패스 |
| T12 | Multi-hop 검색 (P1) | ✅ 완료 — `--depth 2` |
| T13 | Community Detection + Reports (P2) | ✅ 완료 — Louvain(Go) + LLM 리포트 |
| T14 | Reranker (P3) | ✅ 완료 — `--rerank` |
| T15 | 토큰 예산 관리 (P4) | ✅ 완료 — `--max-tokens` |
| T16 | Gleaning 루프 (P5) | ✅ 완료 — `--gleaning` |
| T17 | YAML 템플릿 시스템 (P6) | ✅ 완료 — `templates/` |
| T18 | MCP 서버 (P7) | ✅ 완료 — mark3labs/mcp-go v0.55.0 |
| T19 | RSS ingest | ✅ 완료 — `rss_ingest.go` |
| T20 | Neo4j 스토어 구현 | ✅ 완료 — `neo4j_graph.go`/`neo4j_vector.go`/`neo4j_search.go` |
| T21 | DuckDB → Neo4j 마이그레이션 | ✅ 완료 — `migrate` 명령어, ~30초, API 0회 |
| T22 | Lucene Fulltext BM25 검색 | ✅ 완료 — `entity_fts`/`chunk_fts` |
| T23 | HNSW Vector 인덱스 | ✅ 완료 — 1024dim, cosine |
| T24 | SearchStore 인터페이스 추상화 | ✅ 완료 — DuckDB/Neo4j 양쪽 구현 |
| T25 | LLM 추출 전환 (3-Tier NER 제거) | ✅ 완료 — GLM-5.2-Instant LightRAG 단일 패스 |
| T26 | legacy NER 파일 삭제 | ✅ 완료 — gliner/kiwi/mecab/pipeline/dual + 테스트 6개 |
| T26.5 | Hermes 대화 sync_turn ingest (alembic) | ✅ 완료 — 매 턴 종료 시 대화 내용 → LLM 추출 → KG upsert (`source="hermes"`, 노드 574/엣지 691) |
| T27 | MCP HTTP transport (Streamable HTTP) + launchd 서비스 | ✅ 완료 — `--transport http --addr :9100`, `com.hyuncello.kg-mcp` plist, cloudflared 터널 (`kg-mcp.hyuncello.com`) |
| T27.5 | Neo4j bind mount 전환 | ✅ 완료 — Docker named volume `neo4j-kg-data` → 로컬 폴더 `workspace/neo4j-data` (1.6GB) |

## 대기

| ID | 작업 | 상태 |
|----|------|------|
| T28 | Neo4j native fulltext 검증 (한국어 CJK analyzer) | ⏳ 대기 |
| T29 | 하이브리드 단일 Cypher UNION (Go RRF → Cypher UNION) | ⏳ 대기 |
| T30 | 배치 ingest 병렬화 (LLM 병렬 + Neo4j 동시 쓰기) | ⏳ 대기 |
| T31 | 재수집 (GLM-5.2 + 한국어 프롬프트 + Linear/Notion 본문) | ⏳ 대기 |
| T32 | RSS 실제 수집 (Engineering Blogs OPML + awesome-devblog) | ⏳ 대기 |
| T33 | JSON parse retry 로직 (GLM-5.2-Instant JSON 오류) | ⏳ 대기 |
| T34 | Neo4j GDS 커뮤니티 감지 (Go Louvain → GDS) | ⏳ 대기 |
| T35 | 별칭 정규화 확장 (AROBOT↔AeiROBOT 등) | ⏳ 대기 |
| T36 | VDB 청크 품질 개선 (Slack 과대 점유 구조) | ⏳ 대기 |
