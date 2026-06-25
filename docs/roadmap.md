# 로드맵

## 완료 (요약)

전체 완료 항목은 [architecture/overview.md](architecture/overview.md) 참고.

- ✅ Go 전면 재작성 (Python → Go 코어 + Python provider)
- ✅ Neo4j 5 스토어 (DuckDB fallback 유지)
- ✅ LLM 추출 (GLM-5.2-Instant, LightRAG 단일 패스)
- ✅ 4-way RRF 검색 (graph + vector + keyword + community)
- ✅ MCP 서버 (8 도구, stdio + HTTP, group_id + temporal + templates)
- ✅ Entity Resolution (4-tier + channel activity + decision log)
- ✅ Ingest 성능 (9시간 → 30분, batch upsert + NER pre-filter)
- ✅ 증분 모드 (watermark 기반)

## TODO

### 단기

- ⏳ Neo4j native fulltext 한국어 CJK analyzer 적용 검토
- ⏳ 하이브리드 단일 Cypher UNION (Go RRF ~500줄 → Cypher ~100줄)
- ⏳ 배치 ingest LLM 병렬화 (worker pool 튜닝)
- ⏳ JSON parse retry 로직 (GLM-5.2-Instant JSON 포맷 오류)
- ⏳ include_historical 파라미터 실제 동작 구현 (T40)
- ⏳ group_id 기반 접근 제어 (T41)

### 중기

- ⏳ 재수집 (GLM-5.2 풀 모델 + 한국어 프롬프트 개선)
- ⏳ Linear/Notion 본문 추출 (현재 메타데이터만)
- ⏳ RSS 실제 수집 (Engineering Blogs OPML + awesome-devblog YAML)
- ⏳ Neo4j GDS 커뮤니티 감지 (Go 메모리 Louvain → GDS)
- ⏳ Episode 기반 provenance (Graphiti 패턴)
- ⏳ Zep 스타일 자동 Context Block 지능화

### 장기

- ⏳ Letta 스타일 Core Memory vs Archival Memory 계층화
- ⏳ Zep 스타일 Jinja-like Context Templates (사용자 정의)
- ⏳ Mem0 스타일 시간 인식 검색 (특정 시점 유효 팩트 조회)
- ⏳ 다중 에이전트 협업 패턴 (group_id 공유/분리)

### 유지 결정 (변경 안 함)

- **Go 단일 바이너리**: 운영상 최대 강점
- **RRF**: LightRAG `mix` 모드와 동급. 가중치 튜닝만 검토
- **DuckDB fallback**: Neo4j 장애 시 자동 fallback
