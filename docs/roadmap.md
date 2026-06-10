# hyuncello_kg 로드맵

> 마지막 업데이트: 2026-06-11

---

## 1. 현재 상태

| Phase | 상태 | 내용 |
|-------|------|------|
| Phase 0 | ✅ 완료 | Go 1.26.4 + DuckDB 1.5.3 환경 구축 |
| Phase 1 | ✅ 완료 | model + store 구현 |
| Phase 2 | ✅ 완료 | query 파이프라인 + extract 모듈 + CLI 8 서브커맨드 + Python GoBridge 래퍼 + 전체 빌드 검증 |
| Phase 3 | ⏳ 대기 | ingest 실구현 — Linear/Notion/Slack 소스→DuckDB 삽입 |
| Phase 4 | ⏳ 대기 | 최적화 — 벤치마크, 고루틴 병렬 프리페치, 크로스 컴파일 |

---

## 2. Phase 3 상세 TODO — ingest 실구현

- [ ] **ingest 서브커맨드 실구현** (현재 stats만 표시)
  - [ ] Linear API → Go HTTP 클라이언트 → DuckDB 삽입 (Python cron 대체)
  - [ ] Notion API → Go HTTP 클라이언트 → DuckDB 삽입
  - [ ] Slack 메시지 → DualExtractor → DuckDB 삽입
- [ ] **provenance 14필드 DB 실반영** (현재 스키마에 미반영)
- [ ] **source 추론 보정** (unknown/other → 실제 소스 재분류)
- [ ] **sync_turn Go 실구현** (현재 CLI 스텁만 있음)

---

## 3. Phase 4 상세 TODO — 최적화

- [ ] 쿼리 파이프라인 벤치마크 (Go vs Python 응답시간 비교)
- [ ] 고루틴 병렬 프리페치 (3-way 검색 병렬화 개선)
- [ ] 크로스 컴파일 (darwin/arm64 지원)
- [ ] VDB 청크 품질 개선 + 재구축

---

## 4. 품질 개선 TODO (Phase 무관)

- [ ] sync_turn NER 품질: 일반명사 person 오분류 수정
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
