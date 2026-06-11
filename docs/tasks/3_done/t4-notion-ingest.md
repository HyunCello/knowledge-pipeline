# T4. Notion → KG 직삽입 파이프라인

> 완료일: 2026-06-12
> 상태: ✅

## 목표

Notion API → Go ingest → DuckDB nodes/edges 직삽입

## 완료 작업

- [x] `internal/ingest/notion_client.go` — Notion REST API 클라이언트 (381줄)
  - QueryDatabase/GetPage/GetBlockChildren/Search + 재시도+페이지네이션+rate limit
  - **Notion API 버전 `2022-06-28` 고정** (`2025-09-03`에서 POST /query 400 에러)
- [x] `internal/ingest/notion_mapper.go` — 페이지→노드, 관계→엣지 매핑
- [x] `internal/ingest/notion_ingest.go` — 오케스트레이터
- [x] Notion DB ID 2개 (조회/종료) 활용
- [x] `hyuncello-kg ingest --source notion` 실제 동작 확인
- [x] `ensureSchema()` 자동생성 — NewDuckDBGraphStore 오픈 시 nodes/edges/vdb CREATE TABLE IF NOT EXISTS

## 실제 실행 결과 (2026-06-12)

- 69페이지 (조회 18 + 종료 51) → 71 nodes, 69 edges
- provenance: confidence=0.85, origin="notion"

## 검증

`hyuncello-kg ingest --source notion` → DuckDB에 Notion 소스 노드 삽입, origin="notion" ✅
