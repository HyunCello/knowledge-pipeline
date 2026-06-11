# 데이터 파이프라인 태스크

> Updated: 2026-06-12
> 완료된 작업 상세: `3_done/` 디렉토리 참조

---

## T2. 🔴 VDB 전체 초기화 + KG→VDB 파생 코드 작성

**목표**: 레거시 VDB(source=other, source_node_id=NULL)를 폐기하고, KG에서 파생되는 VDB로 재구축

**작업**:
- [ ] DuckDB vdb 테이블 TRUNCATE (1,319개 레거시 청크 전부 삭제)
- [ ] KG 노드→VDB 파생 코드: `internal/reindex/kg_to_vdb.go`
  - nodes + 관련 edges → 텍스트 구성
  - KURE-v1 임베딩 → vdb INSERT (source_node_id 채움)
- [ ] `hyuncello-kg reindex --source kg` 서브커맨드 추가
- [ ] data-flow.md VDB 현황 테이블 실제값으로 업데이트

**검증**: VDB 청크의 source_node_id 전부 NON-NULL, source가 실제 소스명

**선행**: T3~T5 완료 후 (KG에 데이터가 있어야 파생 가능)

---

## T5. 🟡 Slack → KG LLM triple 추출 파이프라인

**목표**: Slack 메시지 → 3-tier NER + LLM triple → KG 삽입

**작업**:
- [ ] `internal/ingest/slack.go` 작성
  - Slack Web API 클라이언트 (conversations.history, channels)
  - 메타데이터(채널/작성자/TS) → 직삽입
  - 본문 → 3-tier NER (GLiNER→Kiwi→MeCab) → LLM triple 추출
- [ ] `llm_extract.go`에 (subject, predicate, object) triple 구조화 로직 추가
  - 현재 엔티티 추출만, triple 생성 없음
- [ ] confidence=0.65, origin="slack"
- [ ] `hyuncello-kg ingest --source slack` 실제 동작 확인
- [ ] xoxp- 유저토큰 사용 (봇토큰은 채널 0개 참여)

**검증**: Slack 메시지 → KG에 엔티티 노드 + 관계 엣지 삽입

**비고**: 레거시 VDB에 Slack 229 chunks / KG 48 nodes 존재. T5에서 Go ingest로 재구축

---

## T6. 🟡 Inbox 인프라 구축

**목표**: 외부에서 raw 데이터를 던질 수 있는 드랍존 + 자동 처리

**작업**:
- [ ] `~/.hermes/inbox/{links,files,notes/}` 디렉토리 생성
- [ ] `internal/ingest/inbox.go` 작성
  - 타입별 extractor: URL→readability, PDF→pymupdf, 이미지→Vision/OCR, 텍스트→그대로
  - 추출 텍스트 → KG 인제스트 (직삽입 or LLM triple)
- [ ] Telegram→inbox 저장 로직 (Hermes 스킬 또는 provider.py 훅)
- [ ] iOS Shortcut용 API 엔드포인트 (선택)
- [ ] Inbox 처리 cron (선택: 주기적 inbox 비우기→KG 인제스트)

**검증**: Telegram에서 링크 하나 보내기 → inbox 저장 → KG 인제스트 → 검색 가능

---

## T7. 🟠 provider.py 기능 완성

**목표**: prefetch, kg_insert, alembic 실제 동작

**작업**:
- [ ] `prefetch()` 구현 — 현재 빈 문자열 반환
  - on_turn_start → Go query → system_prompt_block에 KG 컨텍스트 주입
- [ ] `kg_insert` 구현 — 현재 스텁 (success: true, note: "pending")
  - Go insert 서브커맨드 연결
- [ ] `alembic()` extract→삽입 연결 — 엔티티 추출 후 KG 삽입 안 됨
  - extract 결과 → 노드/엣지 upsert

**검증**: prefetch 시 KG 컨텍스트 자동 주입, kg_insert 실제 동작, alembic 후 검색 가능

---

## T8. 🟠 Cron 인덱싱 파이프라인 정비

**목표**: 정기 KG 인덱싱 + VDB 파생 + Obsidian 시각화 cron 구성

**작업**:
- [ ] Linear→KG cron 수정 (linear_to_kg.py→Go ingest로 대체)
- [ ] Notion→KG 인덱싱 cron 신규 생성
- [ ] Slack→KG 인덱싱 cron 신규 생성
- [ ] KG→VDB 파생 cron 신규 생성 (reindex --source kg)
- [ ] KG→Obsidian 시각화 cron 신규/수정 (degree≥3 노드 마크다운)
- [ ] Inbox 처리 cron 신규 생성 (선택)

**검증**: 각 cron이 정상 실행 → KG/VDB/Obsidian에 데이터 반영

---

## 의존 관계

```
T1 ✅ ──→ T2 (VDB 초기화+파생)
T3 ✅ ──→ T2
T4 ✅ ──→ T2
T5 ⏳ ──→ T2

T3, T4, T5 ──→ T8 (cron 정비)
T6 ──→ 독립 (T3~T5 완료 후 inbox→KG 연결)
T7 ──→ 독립 (ingest와 무관)
```

**권장 순서**: ~~T1~~ → ~~T3~~ → ~~T4~~ → **T5** → T2 → T6 → T7 → T8

---

## 알려진 이슈

- **Linear NULL 바인딩**: ~15개 노드 `could not bind parameter`. NULL→빈 문자열 COALESCE 필요
- **Notion API 버전**: `2025-09-03` 사용 불가. `2022-06-28` 고정
