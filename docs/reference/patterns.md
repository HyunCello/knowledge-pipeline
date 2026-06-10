# 번들 메모리 프로바이더 패턴

> 2026-06-10 | Hermes 번들 4종 분석 → hyuncello_kg 적용 포인트

## holographic — 관심사 분리

- **Repository** (store.py): SQLite 영속화 + 엔티티 해석. SQL은 MemoryStore 내에 캡슐화
- **Strategy** (retrieval.py): 검색 전략 조합 (FTS5/Jaccard/HRR). numpy 불가 시 자동 비율 재분배
- **Adapter** (__init__.py): MemoryProvider ABC → 도메인 변환

→ hyuncello_kg: GraphStore Port = Repository, Query Pipeline Retrieve = Strategy

## retaindb — 안전성

- **Write-Behind Queue**: SQLite pending_events → 백그라운드 순차 처리 → 성공 시 DELETE
- **Overlay Builder**: 다중 소스 중복 제거 (우선순위 오버레이)

→ hyuncello_kg: Event Bus = Write-Behind Queue, Format 필터 = Overlay

## hindsight — 종료 보호

- **atexit.register** → writer drain 보장
- **Single-Writer Loop**: 경쟁 없음, 순차 보장
- **Embedded Retry**: 연결 끊김 시 재시도

→ hyuncello_kg: atexit + Single-Writer (Event Bus)

## honcho — Context 최적화

- **Cadence Gate**: 매턴 무조건 주입 방지
- **Stale Guard**: 오래된 prefetch 결과 오염 방지
- **Multi-Pass Bail-out**: 비용 대비 효율 (깊이 적응)

→ hyuncello_kg: injection_cadence, prefetch 유통기한, Reasoning Heuristic
