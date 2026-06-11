# hyuncello_kg 로드맵

> 마지막 업데이트: 2026-06-12

---

## 1. 현재 상태

| Phase | 상태 | 내용 |
|-------|------|------|
| Phase 0 | ✅ 완료 | Go 1.26.4 + DuckDB 1.5.3 환경 구축 |
| Phase 1 | ✅ 완료 | model + store 구현 |
| Phase 2 | ✅ 완료 | query 파이프라인 + extract 모듈 + CLI 8 서브커맨드 + Python GoBridge 래퍼 + 전체 빌드 검증 |
| Phase 3 | 🔄 진행 중 | ingest 실구현 — Linear/Notion 완료, Slack 진행 중 |
| Phase 4 | ⏳ 대기 | 최적화 — 벤치마크, 고루틴 병렬 프리페치, 크로스 컴파일 |

---

## 2. Phase 3 상세 — ingest 실구현

### ✅ Linear → KG 직삽입
- [x] `internal/ingest/linear_client.go` — GraphQL 클라이언트
- [x] `internal/ingest/linear_mapper.go` — 매핑 + 결정론적 UUID v5
- [x] `internal/ingest/linear_ingest.go` — 파이프라인 오케스트레이터
- [x] `hyuncello-kg ingest --source linear` 실제 동작
- [x] `scripts/linear_to_kg.py` → Go ingest로 완전 대체
- 실제 결과: 125 issues, 16 projects, 7 users → **144 nodes / 374 edges**
- 알려진 이슈: ~15개 노드 NULL 바인딩 에러

### ✅ Notion → KG 직삽입
- [x] `internal/ingest/notion_client.go` — REST API 클라이언트 (v2022-06-28)
- [x] `internal/ingest/notion_mapper.go` — 매핑
- [x] `internal/ingest/notion_ingest.go` — 파이프라인 오케스트레이터
- [x] `hyuncello-kg ingest --source notion` 실제 동작
- [x] `ensureSchema()` 자동생성 추가
- 실제 결과: 69페이지 → **71 nodes / 69 edges**
- 알려진 이슈: Notion API `2025-09-03` POST /query 400 → `2022-06-28` 고정

### ⏳ Slack → KG LLM triple (T5)
- [ ] `internal/ingest/slack_client.go` — Slack Web API (xoxp- 유저토큰)
- [ ] `internal/ingest/slack_mapper.go` — 메타 직삽입 + 본문 NER/triple
- [ ] `internal/ingest/slack_ingest.go` — 파이프라인 오케스트레이터
- [ ] 3-tier NER (GLiNER→Kiwi→MeCab) → LLM triple 추출 로직
- [ ] `hyuncello-kg ingest --source slack` 실제 동작

### ⏳ VDB 파생 (T2, T3~T5 완료 후)
- [ ] DuckDB vdb TRUNCATE (레거시 1,319 청크)
- [ ] `internal/reindex/kg_to_vdb.go` — KG 노드→VDB 파생
- [ ] `hyuncello-kg reindex --source kg` 서브커맨드

### ⏳ 기타
- [ ] provenance 14필드 DB 실반영 (현재 스키마에 미반영)
- [ ] source 추론 보정 (unknown/other → 실제 소스 재분류)
- [ ] alembic Go 실구현 (현재 CLI 스텁만 있음)

---

## 3. Phase 4 상세 TODO — 최적화

- [ ] 쿼리 파이프라인 벤치마크 (Go vs Python 응답시간 비교)
- [ ] 고루틴 병렬 프리페치 (3-way 검색 병렬화 개선)
- [ ] 크로스 컴파일 (darwin/arm64 지원)
- [ ] VDB 청크 품질 개선 + 재구축

---

## 4. 품질 개선 TODO (Phase 무관)

- [ ] Linear NULL 바인딩 수정 (NULL → 빈 문자열 변환)
- [ ] alembic NER 품질: 일반명사 person 오분류 수정
- [ ] 엔티티 alias 자동 추론 (박시형/phillip/shpark 같은 변형)
- [ ] FTS5 한글 토크나이저 → DuckDB n-gram 대체 (keyword_search 품질)
- [ ] VDB 재구축 (기존 청크 품질 개선)
- [ ] #7 _EXTRACT_PROMPT JSON 파싱 개선

---

## 5. 인프라/운영 TODO

- [ ] CF 1010 해결 (hermes-gateway.hyuncello.com Browser Integrity Check)
- [ ] connection.json 재설정
- [ ] nick 프로필 영구 차단
- [ ] remote gateway 세션 분리/데이터 손실 원인 조사
- [ ] 백업 정리 (hyuncello_kg.bak.pre_merge/, knowledge-pipeline/)

---

## 6. NER 인프라

| 엔진 | 포트 | 상태 | 비고 |
|------|------|------|------|
| GLiNER | 9999 | Python uv | 제로샷 NER 주축 |
| Kiwi | 9998 | Python uv | 한국어 형태소 분석 |
| MeCab | 9997 | Python uv | 보조 분석기 |

- idle 10분 자동 종료 (IdleWatcher)
- Hermes lazy start: 필요 시 Go에서 subprocess로 Python 서버 기동
