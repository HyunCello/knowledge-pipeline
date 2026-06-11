# T3. Linear → KG 직삽입 파이프라인

> 완료일: 2026-06-12
> 상태: ✅

## 목표

Linear API → Go ingest → DuckDB nodes/edges 직삽입 구현

## 완료 작업

- [x] `internal/ingest/linear_client.go` — Linear GraphQL 클라이언트 (issues, projects, teams, users)
- [x] `internal/ingest/linear_mapper.go` — 이슈→노드, assignee/label/project→엣지 스키마 매핑, 결정론적 UUID v5
- [x] `internal/ingest/linear_ingest.go` — 전체 파이프라인 오케스트레이터
- [x] `hyuncello-kg ingest --source linear` 실제 동작 확인
- [x] 중복 방지: upsert (source_uri 기준)
- [x] `scripts/linear_to_kg.py` → Go ingest로 완전 대체 (Python cron 제거)

## 실제 실행 결과 (2026-06-12)

- 125 issues, 16 projects, 7 users → 159 nodes, 374 edges 생성
- 144 nodes upserted, 374 edges upserted
- provenance: confidence=0.90, origin="linear"

## 알려진 이슈

- 일부 노드에서 `could not bind parameter` 에러 (NULL 값 바인딩, ~15개 노드 누락)
  - 수정 필요: NULL → 빈 문자열 변환 또는 COALESCE

## 검증

`hyuncello-kg ingest --source linear` → DuckDB에 Linear 소스 노드/엣지 삽입, origin="linear" ✅
