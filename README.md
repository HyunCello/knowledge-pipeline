# hyuncello_kg

Hermes Agent 커스텀 메모리 프로바이더. 개인 지식 그래프(KG) + 벡터 DB + RRF 하이브리드 검색으로 에이전트에 맥락적 기억을 제공한다.

## 아키텍처

```
Hermes Agent
  └─ provider.py (Python 래퍼, GoBridge subprocess 호출)
       └─ bin/hyuncello-kg (Go 단일 바이너리)
            └─ DuckDB 단일 파일 (workspace/duckdb_kg.duckdb)
```

- **Go 바이너리**(`bin/hyuncello-kg`): 모든 검색·삽입·추출 로직을 처리
- **Python 래퍼**(`provider.py`): Hermes 메모리 인터페이스 어댑터, subprocess로 Go 바이너리 호출
- **Go 모듈**: `github.com/hyuncello/kg` / Go 1.26.4

## 핵심 기능

### `kg_search`
3-way 검색 → RRF 병합으로 결과를 반환한다.

| 검색 경로 | 방식 | RRF 가중치 |
|-----------|------|-----------|
| 그래프 | 1-hop 이웃 탐색 | 0.4 |
| 벡터 | 코사인 유사도 | 0.4 |
| 키워드 | LIKE 패턴 매칭 | 0.2 |

### `kg_insert`
엔티티/관계를 KG에 삽입한다. 엔티티 추출은 MeCab 우선, 실패 시 LLM 폴백.

### `kg_factcheck`
KG에 저장된 노드/엣지의 origin과 confidence를 조회해 사실 검증.

## 데이터 소스 & SoT 체계

**데이터 소스**

- **Linear** → 직삽입 (구조화된 데이터)
- **Notion** → 직삽입 (구조화된 데이터)
- **Slack** → LLM 추출 (비구조 → 엔티티/관계)
- **Obsidian** → LLM 추출 (비구조 → 엔티티/관계)

**Source of Truth 체계**

- **KG** = Source of Truth (정합성 기준)
- **Obsidian** = 뷰어 + raw 드랍존 (사람이 읽고 편집)
- **VDB** = 보조 인덱스 (의미 검색 전용)

## 빠른 시작

```bash
# 상태 확인
bin/hyuncello-kg stats
# → nodes: 3216, edges: 4000, vdb chunks: 1319

# 버전
bin/hyuncello-kg version

# 검색
bin/hyuncello-kg query "휴가 정책"

# 1-hop 탐색
bin/hyuncello-kg hop "홍길동"

# 노드 조회
bin/hyuncello-kg get-node "홍길동"

# 엔티티 추출
bin/hyuncello-kg extract "삼성전자는 2024년에 280조 원의 매출을 기록했다"

# 데이터 수집
bin/hyuncello-kg ingest --source slack --input messages.json

# 턴 동기화
bin/hyuncello-kg sync-turn "사용자가 물어본 내용"
```

## 문서 인덱스

- [아키텍처 상세](docs/architecture.md)
- [데이터 흐름](docs/data-flow.md)
- [Go 리디자인 태스크](docs/tasks/go-redesign.md)
- [DuckDB 스키마](docs/reference/duckdb-schema.md)
- [패턴 레퍼런스](docs/reference/patterns.md)
- [아카이브](docs/archive/): DuckDB 마이그레이션, 통합 아키텍처, 마이그레이션 플랜, 아키텍처 비교

## 현재 상태

- **Phase 2** — 완료 (Go 바이너리 + DuckDB 스토리지 + 3-way RRF 검색 + 3개 툴)
- **Phase 3** — 대기 (크로스 소스 정합성, 자동 충돌 해결)
- **Phase 4** — 대기 (실시간 동기화, 양방향 Obsidian 라이트)
