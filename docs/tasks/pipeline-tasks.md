# 데이터 파이프라인 태스크

> Updated: 2026-06-11 — data-flow.md v2 기준 갭 분석에서 도출

---

## T1. 🔴 Obsidian 소스 코드 제거

**목표**: Obsidian을 입력 소스에서 완전 제거, 출력(시각화) 전용으로 명확화

**작업**:
- [ ] `internal/reindex/obsidian.go` 삭제 (114줄)
- [ ] `cmd/hyuncello-kg/reindex.go`에서 obsidian 분기 제거 (case "obsidian", validSources, sourceList)
- [ ] `config/config.go`에서 `DefaultObsidianVaultPath` 상수 제거
- [ ] `config.yaml`에서 `paths.vault` 제거 (obsidian 출력 경로는 유지: obsidian_e, obsidian_moc 등)
- [ ] Go 전체 `grep "obsidian"` 15개 참조 정리
- [ ] `README.md` 업데이트 (Obsidian=출력 전용 명시)

**검증**: `grep -rn "obsidian" --include="*.go"` → 소스로서의 참조 0건

---

## T2. 🔴 VDB 전체 초기화 + KG→VDB 파생 코드 작성

**목표**: 레거시 VDB(source=other, source_node_id=NULL)를 폐기하고, KG에서 파생되는 VDB로 재구축

**작업**:
- [ ] DuckDB vdb 테이블 TRUNCATE (1,319개 레거시 청크 전부 삭제)
- [ ] KG 노드→VDB 파생 코드 작성: `internal/reindex/kg_to_vdb.go`
  - nodes + 관련 edges → 텍스트 구성
  - KURE-v1 임베딩 → vdb INSERT (source_node_id 채움)
- [ ] `hyuncello-kg reindex --source kg` 서브커맨드 추가 (또는 `hyuncello-kg derive-vdb`)
- [ ] data-flow.md VDB 현황 테이블 실제값으로 업데이트

**검증**: VDB 청크의 source_node_id가 전부 NON-NULL, source가 "linear"/"notion"/"slack" 등 실제 소스

---

## T3. 🔴 Linear → KG 직삽입 파이프라인

**목표**: Linear API → Go ingest → DuckDB nodes/edges 직삽입 구현

**작업**:
- [ ] `internal/ingest/linear.go` 작성
  - Linear GraphQL 클라이언트 (issues, projects, teams, users, comments)
  - 이슈→노드, assignee/label/project→엣지 스키마 매핑
  - confidence=0.90, origin="linear", provenance 필드 채움
- [ ] `scripts/linear_to_kg.py` 작성 (또는 Go ingest로 완전 대체)
  - 현재 cron이 참조하나 파일이 없어 실패 중
- [ ] `hyuncello-kg ingest --source linear` 실제 동작 확인
- [ ] 중복 방지: upsert (source_uri 기준)

**검증**: `hyuncello-kg ingest --source linear` → DuckDB에 Linear 소스 노드/엣지 삽입, origin="linear"

---

## T4. 🟡 Notion → KG 직삽입 파이프라인

**목표**: Notion API → Go ingest → DuckDB nodes/edges 직삽입

**작업**:
- [ ] `internal/ingest/notion.go` 작성
  - Notion REST API 클라이언트 (pages, databases, blocks)
  - 페이지→노드, 관계→엣지 스키마 매핑
  - confidence=0.85, origin="notion"
- [ ] Notion DB ID 2개 (조회/종료) 활용
- [ ] `hyuncello-kg ingest --source notion` 실제 동작 확인

**검증**: `hyuncello-kg ingest --source notion` → DuckDB에 Notion 소스 노드 삽입, origin="notion"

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

**검증**: Slack 메시지 → KG에 엔티티 노드 + 관계 엣지 삽입

---

## T6. 🟡 Inbox 인프라 구축

**목표**: 외부에서 raw 데이터를 던질 수 있는 드랍존 + 자동 처리

**작업**:
- [ ] `~/.hermes/inbox/{links,files,notes/}` 디렉토리 생성
- [ ] `internal/ingest/inbox.go` 작성
  - 타입별 extractor: URL→readability, PDF→pymupdf, 이미지→Vision/OCR, 텍스트→그대로
  - 추출 텍스트 → KG 인제스트 (직삽입 or LLM triple)
- [ ] Telegram→inbox 저장 로직 (Hermes 스킬 또는 provider.py 훅)
  - "이거 inbox에 넣어" → inbox 디렉토리에 파일 저장
  - 파일/이미지/링크 자동 분류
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
T1 (Obsidian 제거) ──→ T2 (VDB 초기화+파생)
                    ──→ T3, T4, T5 (ingest 구현)
                    
T3, T4, T5 (ingest) ──→ T2 (KG→VDB 파생)
                     ──→ T8 (cron 정비)

T6 (Inbox) ──→ 독립 (T3~T5 완료 후 inbox→KG 연결)
T7 (provider) ──→ 독립 (ingest와 무관)

권장 순서: T1 → T3 → T4 → T5 → T2 → T6 → T7 → T8
```
