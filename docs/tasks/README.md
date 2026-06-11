# Tasks 가이드

> Updated: 2026-06-12

이 디렉토리는 hyuncello_kg 프로젝트의 작업 관리 공간이다.

---

## 디렉토리 구조

```
docs/tasks/
├── README.md              ← 이 파일. 사용법 가이드
├── pipeline-tasks.md      ← 파이프라인 태스크 마스터 목록 (T1~T8)
├── 1_in_progress/         ← 현재 진행 중인 작업 문서
│   └── go-redesign.md     ← Go 재설계 상세 문서
├── 2_backlog/             ← 대기 중인 작업
└── 3_done/                ← 완료된 작업 (아카이브)
```

---

## 작업 흐름

### 1. 작업 시작 전

새 작업을 시작할 때:

1. **pipeline-tasks.md**에서 해당 태스크 상태 확인
2. **1_in_progress/**에 작업 문서 생성 (또는 기존 문서 업데이트)
3. 문서에 목표, 진행 상황, 결정 사항 기록

### 2. 작업 진행 중

- 작업 문서에 진행 상황 업데이트
- 중요 결정, 트레이드오프, 에러/해결 내역 기록
- `pipeline-tasks.md`의 체크리스트 항목 업데이트

### 3. 작업 완료 시

1. `pipeline-tasks.md`에서 태스크를 ✅로 변경
2. 작업 문서를 **1_in_progress/** → **3_done/**으로 이동
3. 관련 독스(ARCHITECTURE.md, data-flow.md, roadmap.md) 업데이트

---

## 파일 네이밍 규칙

- `pipeline-tasks.md` — 고정 파일명. 마스터 태스크 목록
- `1_in_progress/` — 진행 중 작업: `{작업명}.md` (예: `slack-ingest.md`)
- `2_backlog/` — 대기 작업: `{작업명}.md`
- `3_done/` — 완료 작업: `{작업명}.md` (이동만, 수정 금지)

---

## pipeline-tasks.md 상태 표기

| 표기 | 의미 |
|------|------|
| 🔴 | 우선순위 높음, 미시작 |
| 🟡 | 우선순위 보통, 미시작 |
| 🟠 | 우선순위 낮음, 미시작 |
| ⏳ | 진행 중 |
| ✅ | 완료 |

---

## 독스 동기화 체크리스트

작업 완료 시 아래 독스가 최신인지 확인:

- [ ] `pipeline-tasks.md` — 태스크 상태 + 체크리스트
- [ ] `docs/ARCHITECTURE.md` — 구조 변경 시
- [ ] `docs/data-flow.md` — 데이터 흐름 변경 시
- [ ] `docs/roadmap.md` — Phase 진행 상황 변경 시

---

## 현재 진행 상황 (요약)

| 태스크 | 상태 | 비고 |
|--------|------|------|
| T1. Obsidian 소스 제거 | ✅ | |
| T2. VDB 초기화 + KG→VDB 파생 | 대기 | T3~T5 완료 후 |
| T3. Linear → KG 직삽입 | ✅ | 144 nodes / 374 edges |
| T4. Notion → KG 직삽입 | ✅ | 71 nodes / 69 edges |
| T5. Slack → KG LLM triple | ⏳ | 다음 작업 |
| T6. Inbox 인프라 | 대기 | |
| T7. provider.py 기능 완성 | 대기 | |
| T8. Cron 인덱싱 정비 | 대기 | |
