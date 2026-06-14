# 설계 패턴

## IngestPipeline: Chunk→병렬

IngestPipeline이 Chunk를 받아 2개 goroutine으로 동시 처리:

- **VDB goroutine**: 배치(16) 단위 임베딩 → DuckDB vdb upsert
- **KG goroutine**: NER worker pool(4) → Node/Edge upsert

소스별 분기 없이 단일 파이프라인. "데이터가 쪼개지는 게 싫다" 철학.

## 3-Tier NER: 계단식 병합

상위 티어가 항상 우선. 하위 티어는 미검출 엔티티만 보강.

```
GLiNER (Tier 1) → 결과 집합 A
Kiwi   (Tier 2) → 결과 집합 B (A와 겹치지 않는 것만 추가)
MeCab  (Tier 3) → 결과 집합 C (A∪B와 겹치지 않는 것만 추가)
```

- 조사 후위 제거: 은/는/이/가/을/를/도/에/로
- subsume 필터: "에이"가 "에이로봇"에 포함되면 제거
- MeCab 서버 불가 시 heuristic 폴백 (Tier 4)

## RRF: 3-way 병렬 검색

graph + keyword + vector 3경로를 goroutine으로 병렬 실행 후 RRF 병합.

- RRF 공식: `weight / (k + rank + 1)` (k=60)
- 가중치: graph=0.4, vector=0.4, keyword=0.2
- doc_id 기준 중복 제거 + 점수 누적

## DuckDB: INSERT OR REPLACE

go-duckdb 바인딩 버그 회피를 위해 `INSERT OR REPLACE` 기반 upsert 사용.
실패 시 최대 3회 재시도 (지수 백오프).

## NER 서버: 유휴 자동 종료

모든 NER 서버에 IdleWatcher 장착.
마지막 요청 후 N초(기본 600초) 경과 시 `os._exit(0)` 자동 종료.
launchd KeepAlive=false와 연동하여 리소스 절약.
