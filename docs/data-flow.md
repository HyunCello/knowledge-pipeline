# 데이터 흐름

> Updated: 2026-06-12 (v3 — T1/T3/T4 완료 반영, 실제 실행 결과 추가)

## 0. 아키텍처 원칙

```
소스 (Linear, Notion, Slack, Inbox)
        ↓
      KG (Source of Truth)
        ↓
    ┌───┴───┐
   VDB      Obsidian
 (검색엔진)  (시각화)
```

- **KG = Source of Truth** — 모든 지식의 단일 출처
- **VDB = 동등한 검색 파트너** — 의미적 유사도 + 원문 보관 (보조가 아님)
- **Obsidian = 출력 전용** — 시각화 뷰어. 소스(입력)로 사용하지 않음
- **Inbox = raw 드랍존** — 외부에서 던지는 임의 데이터의 수신구

---

## 1. 소스 → KG (인덱싱)

### 1-A. 직삽입 — Linear / Notion

```
API 조회 → Go ingest 서브커맨드 → DuckDB 노드/엣지 직삽입
```

- **Linear**: issues→노드, assignee/label/project→엣지 · confidence=0.90
  - ✅ 실제 결과: 125 issues, 16 projects, 7 users → 144 nodes, 374 edges (2026-06-12)
  - 알려진 이슈: ~15개 노드 NULL 바인딩 에러로 누락
- **Notion**: 페이지→노드 · confidence=0.85
  - ✅ 실제 결과: 69페이지 → 71 nodes, 69 edges (2026-06-12)
  - Notion API 버전 `2022-06-28` 고정 필요 (`2025-09-03` POST /query 400)
- 구조화 데이터이므로 LLM 추출 불필요. 스키마 매핑만으로 KG 구성

### 1-B. LLM triple 추출 — Slack

```
Slack API (xoxp- 유저토큰) → 메시지 텍스트
  → 3-tier NER (GLiNER→Kiwi→MeCab) → 엔티티 추출
  → LLM triple 추출 (subject–predicate–object)
  → DuckDB 노드/엣지 삽입
```

- **Slack**: confidence=0.65 (자유텍스트, 노이즈 많음)
- 하이브리드: 메타데이터(채널/작성자/타임스탬프)는 직삽입, 본문은 LLM triple

### 1-C. alembic — 대화

```
Hermes 세션 텍스트 → extract 서브커맨드 → 엔티티 추출 → DuckDB 삽입
```

- confidence=0.70 (hermes)

### 1-D. Inbox — 외부 입력 (NEW)

```
외부 입력 (Telegram / iOS Shortcut / Slack #inbox / iCloud 폴더)
  ↓
~/.hermes/inbox/
  ├── links/    ← 유튜브 URL, 웹 링크
  ├── files/    ← PDF, 이미지, 문서
  └── notes/    ← 빠른 메모, 음성 전사
  ↓
Step 1: 타입별 추출
  유튜브   → transcript API
  PDF      → 텍스트 추출 (pymupdf)
  이미지   → OCR / Vision API
  URL      → 웹 스크랩 (readability)
  텍스트   → 그대로
  ↓
Step 2: KG 인제스트
  구조화 정보? → 직삽입
  자유텍스트?  → LLM triple 추출 → KG 삽입
  ↓
Step 3: VDB 파생 (KG 노드 → 임베딩 → VDB)
```

- **Inbox**는 raw 데이터의 임시 대기소. 처리 후 보관/삭제
- Obsidian과 분리 → Obsidian은 깔끔한 시각화만 유지

---

## 2. KG → VDB (파생 인덱싱)

```
DuckDB nodes/edges
  ↓
노드 설명 + 관련 엣지 → 텍스트 구성
  ↓
KURE-v1 임베딩 (1024dim) → batch API
  ↓
DuckDB vdb 테이블 (chunk_id, source_node_id, source, content, embedding, doc_id, chunk_index)
```

- VDB는 KG에서 **파생**되는 검색 인덱스
- 원문 청크도 VDB에 보관 (검색 시 원문 컨텍스트 제공)
- VDB 재구축 = `hyuncello-kg reindex` CLI

### 현재 VDB 현황 (레거시, 재구축 필요)

| 소스 | chunks | 비고 |
|------|--------|------|
| Obsidian | 745 (56.5%) | **소스에서 제거 완료** (T1) |
| Slack | 229 (17.4%) | T5 완료 후 KG→VDB 파생으로 재구축 |
| Linear | 218 (16.5%) | T3 완료, KG에 144 nodes 반영됨 |
| Notion | 127 (9.6%) | T4 완료, KG에 71 nodes 반영됨 |

→ T2에서 전부 TRUNCATE 후 KG→VDB 파생으로 재구성 (T3~T5 완료 후 실행)

---

## 3. 검색 (쿼리 → 결과)

```
사용자 질문
  → provider.py kg_search
  → subprocess `hyuncello-kg query`
  → QueryPipeline 3-way 병렬 실행:
      graph_search   : 키워드 → 노드 매칭 → 1-hop 확장
      vector_search  : 임베딩 코사인 유사도 (VDB)
      keyword_search : DuckDB LIKE (VDB content)
  → RRF 병합 (graph=0.4, vector=0.4, keyword=0.2, k=60)
  → 상위 N개 노드 + 관련 엣지 + 메타데이터
  → JSON 반환 → provider.py 파싱
```

### Graph vs VDB 역할

| 특성 | Graph Search | Vector Search (VDB) |
|------|-------------|---------------------|
| 강점 | 구조적 관계, 정확 매칭 | 의미적 유사도, 원문 컨텍스트 |
| 약점 | LIKE만 가능, 오타에 취약 | 구조적 관계 파악 불가 |
| 예시 | "박시형" → 관련 이슈/프로젝트 | "로봇" → "자율주행 청소기" 발견 |

- **Graph = VDB = 동등한 1차 신호** (각 0.4)
- **Keyword = 보조 신호** (0.2)

---

## 4. 프리페치 (세션 시작)

```
Hermes on_turn_start
  → provider.py queue_prefetch()
  → 질문 텍스트 → Go query 서브커맨드 실행
  → 결과 → system_prompt_block()에 KG 컨텍스트 주입
  → 이후 턴에서 자동 참조
```

---

## 5. 정기 동기화 (cron)

```
09:10  Linear → KG 직삽입
09:20  KG → Obsidian 시각화 (degree≥3 노드 마크다운)
```

- Obsidian은 **출력 전용**. Cron이 KG 데이터를 Obsidian에 쓰기
- Obsidian에서 읽어서 KG에 넣지 않음

---

## 6. Obsidian 역할 (명확화)

| 역할 | 방향 | 비고 |
|------|------|------|
| 시각화 뷰어 | KG → Obsidian | degree≥3 노드 마크다운 생성 |
| 정기 리포트 | KG → Obsidian | Cron이 스냅샷/리뷰 저장 |
| raw 드랍 | ~~Obsidian~~ → **Inbox** | **더 이상 Obsidian에 직접 드랍하지 않음** |

**과거 문제**: Obsidian에 raw 파일(유튜브 링크, PDF, 메모)을 직접 던지면
→ 시각화 공간이 쓰레기장이 됨 + vault 비대화로 오류
→ Inbox로 분리하여 해결
