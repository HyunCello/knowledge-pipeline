# 데이터 흐름

> Go 전환 후 현재 아키텍처 기준 (2026-06-11)

## 1. 인덱싱 흐름 (소스 → KG)

### 직삽입 — Linear / Notion
```
API 조회 → Go ingest 서브커맨드 → DuckDB 노드/엣지 직삽입
```
- **Linear**: issues→노드, assignee/label→엣지 · confidence=0.90
- **Notion**: 페이지→노드 · confidence=0.85

### LLM 추출 — Slack / Obsidian
```
텍스트 → DualExtractor(MeCab → LLM 폴백) → 엔티티/관계 추출 → DuckDB 삽입
```
- **Slack**: confidence=0.65
- **Obsidian**: confidence=0.80

### sync_turn — 대화
```
Hermes 세션 텍스트 → extract 서브커맨드 → 엔티티 추출 → DuckDB 삽입
```
- confidence=0.70 (hermes)

## 2. 검색 흐름 (쿼리 → 결과)

```
사용자 질문
  → provider.py kg_search
  → subprocess `hyuncello-kg query`
  → QueryPipeline 3-way 병렬 실행:
      graph_search   : 키워드 → 노드 매칭 → 1-hop 확장
      vector_search  : 임베딩 유사도 검색
      keyword_search : DuckDB LIKE 매칭
  → RRF 병합 (graph=0.4, vector=0.4, keyword=0.2, k=60)
  → 상위 N개 노드 + 관련 엣지 + 메타데이터
  → JSON 반환 → provider.py 파싱
```

## 3. 프리페치 흐름 (세션 시작)

```
Hermes on_turn_start
  → provider.py queue_prefetch()
  → 질문 텍스트 → Go query 서브커맨드 실행
  → 결과 → system_prompt_block()에 KG 컨텍스트 주입
  → 이후 턴에서 자동 참조
```

## 4. cron 흐름 (정기 동기화)

```
09:10  Linear → KG 직삽입 → Obsidian 스냅샷
```
