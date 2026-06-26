# Ingest 성능 기록

## 풀 Ingest 이력

### #0 — 2026-06-08 이전 (Python LightRAG 초기)

| 항목 | 값 |
|------|-----|
| 파이프라인 | Python LightRAG (kpipeline) |
| KG 저장 | GraphML 파일 (graph_chunk_entity_relation.graphml) |
| 결과 | 2,601 nodes / 4,776 edges |
| 소요 | 미기록 (인덱싱 프로세스 PID 61107로 실행, 종료됨) |
| 비고 | 노드 타입 전부 unknown (LightRAG이 type 메타데이터 미저장). Slack 수집 코드는 완성됐으나 실행 이력 제로 상태에서 시작. 50채널/49활성/94유저 탐색 |

### #0.5 — 2026-06-08~10 (Python LightRAG 2차)

| 항목 | 값 |
|------|-----|
| 파이프라인 | Python LightRAG (kpipeline) |
| 결과 | 6,452 nodes / 10,659 edges |
| 소요 | 미기록 |
| 비고 | 인덱싱 148 processed / 1 processing / 11 failed. 노드 타입 여전히 unknown. GraphML 9.1MB. 이 시기부터 아키텍처 재검토 시작 |

### #1 — 2026-06-14 (Go 마이그레이션 첫 구동)

| 항목 | 값 |
|------|-----|
| 파이프라인 | Go IngestPipeline 첫 구동 (pipeline.go 신규 작성) |
| 결과 | 11,550 nodes / 28,757 edges / 11,548 VDB chunks |
| 소요 | 미기록 |
| 비고 | Slack이 97% (11,315 nodes). 3-tier NER (GLiNER→Kiwi→MeCab) 구조. MeCab 노이즈 심각 ("에이로봇에서"→"에"). 아키텍처 재검토 계기. Python 9시간 → Go 전환 결정 |

### #1.5 — 2026-06-15~20 (Go 중간 ingest)

| 항목 | 값 |
|------|-----|
| 파이프라인 | Go IngestPipeline (점진적 개선 중) |
| 결과 | structured nodes 21,233 중 17,331 upsert (5분 타임아웃으로 중단) |
| 소요 | 5분+ (타임아웃) |
| 비고 | 카카오톡 ingest 구현 병행 시기. structured node upsert가 대량이 됨. NER extraction phase가 타임아웃의 주원인 |

### #2 — 2026-06-24 (Go 전면 재작성 + LLM-only extraction)

| 항목 | 값 |
|------|-----|
| 데이터 | Slack 48,862 메시지 / 242 채널 / 22,733 chunks |
| 파이프라인 | LLM-only (GLM-5.2-Instant), NER pre-filter, 4-tier entity resolver |
| LLM 타임아웃 | 30s |
| NER 동시성 | 4 goroutine |
| 결과 | 51,866 nodes / 67,185 edges (Entity 29,133 + Chunk 22,733) |
| 소요 | ~30분 |
| 비고 | 3-tier NER → LLM-only 전환. 9시간(Python) → 30분(Go) = 18배. LLM 타임아웃 11회 발생 but NER-only fallback으로 처리. 동명이인(천영훈/이영훈) 완벽 분리 확인 |

### #3 — 2026-06-25 v1 (품질 이슈 수정 후, panic 발생)

| 항목 | 값 |
|------|-----|
| 데이터 | 동일 (48,862 메시지 / 242 채널 / 22,733 chunks) |
| 파이프라인 | 동일 + relation 정규화 + 호칭 stripping + post-filter 강화 |
| LLM 타임아웃 | 30s |
| VDB 완료 | 15:02:20 |
| KG extraction | 15:02 ~ 15:38 (36분) |
| 결과 | **panic** (nil pointer dereference at UpsertEdge) |
| 비고 | 36분간 LLM extraction만 돌다가 Neo4j connection pool 만료 → 죽은 연결 재사용 → panic. "0 nodes, 0 edges"는 panic으로 카운터 할당 못한 것 (extraction 자체는 정상) |

### #4 — 2026-06-25 v2 (panic fix + 김의진 중복 해결, 현재 진행 중)

| 항목 | 값 |
|------|-----|
| 데이터 | 동일 (48,862 메시지 / 242 채널 / 22,733 chunks) |
| 파이프라인 | 동일 + recover() + ConnectionLivenessCheckTimeout=30s + deleted user nameIndex 제외 |
| LLM 타임아웃 | 60s (30s → 60s) |
| NER 동시성 | 4 goroutine |
| 시작 | 17:39:40 |
| VDB 완료 | 18:20:04 (약 40분) |
| KG extraction 완료 | 00:48:40 (익일) |
| 총 소요 | 7시간 9분 |
| panic | **없음** ✅ |
| 결과 | 228,751 nodes / 144,220 edges (KG: 207,493 nodes / 90,794 edges) |
| 비고 | LLM 타임아웃 60s로 늘려서 extraction 더 많이 수행. 호칭 stripping 정상 ("의진쿤"→"의진", "민선생님"→"민선생"). post-filter 정상 ("RobotWorld2025" 노이즈 드랍). 김의진 중복 해결 (삭제된 계정 U0A846NC831 nameIndex 제외). 마지막 LLM 서버 500 에러 발생 (7시간 부하) → NER-only fallback으로 정상 완료. 노드 수 #2 대비 7배 (29,133 → 207,493) — 품질 검증 필요 |

## 타임아웃/구성별 비교

| 버전 | 날짜 | 파이프라인 | LLM 타임아웃 | 시간 | nodes | edges | panic |
|------|------|-----------|-------------|------|-------|-------|-------|
| #0 | 06-08이전 | Python LightRAG | — | 미기록 | 2,601 | 4,776 | — |
| #0.5 | 06-08~10 | Python LightRAG | — | 미기록 | 6,452 | 10,659 | — |
| #1 | 06-14 | Go (3-tier NER) | — | 미기록 | 11,550 | 28,757 | — |
| #1.5 | 06-15~20 | Go (점진개선) | — | 5분(timeout) | 17,331+ | — | — |
| #2 | 06-24 | Go (LLM-only) | 30s | ~30분 | 51,866 | 67,185 | 없음 |
| #3 | 06-25v1 | Go (LLM+fix) | 30s | 36분(panic) | — | — | **발생** |
| #4 | 06-25v2 | Go (LLM+fix+panic) | 60s | 7h9m | 228,751 | 144,220 | 없음 |

## 주요 수정 이력

| 날짜 | 수정 | 파일 |
|------|------|------|
| 06-08 | kpipeline Python 패키지 구축 (ingest/index/refine/sync/query) | kpipeline/ |
| 06-14 | IngestPipeline Go 신규 (chunk→VDB+KG 병렬) | pipeline.go |
| 06-14 | 3-tier NER (GLiNER→Kiwi→MeCab) 구현 | extract/ |
| 06-15~20 | 카카오톡 ingest 구현 (SQLCipher + PBKDF2) | kakao_*.go |
| 06-24 | 3-tier NER → LLM-only 전환, NER pre-filter | llm_extract.go, hybrid_adapter.go |
| 06-24 | 4-tier entity resolver 구현 | entity_resolver.go |
| 06-25 | relation 정규화 매핑 테이블 | relation_normalizer.go |
| 06-25 | 호칭 stripping 강화 (님/쌤/샘/박사님/선생님) | korean_normalizer.go, hybrid_adapter.go |
| 06-25 | post-filter 강화 (common_noun/foreign_word/URL/shell) | llm_extract.go |
| 06-25 | self-loop 방지 | hybrid_adapter.go |
| 06-25 | panic 방지: recover() + nil driver 체크 | pipeline.go, graph.go |
| 06-25 | ConnectionLivenessCheckTimeout=30s | graph.go |
| 06-25 | LLM 타임아웃 30s → 60s | llm_extract.go |
| 06-25 | 김의진 중복 해결: deleted user nameIndex 제외 | slack/resolver.go |

## 비고

- NER hints 라인 수로 정확한 진행률 계산 불가 (chunk당 라인 수 가변, 병렬 4 goroutine)
- 정확한 완료 판단: "Processed N chunks" 또는 "KG done" 로그
- #0~#1은 Python LightRAG / Go 전환 과도기라 정확한 소요 시간 미기록
- #4는 60s 타임아웃으로 인해 #2(30s)보다 5배 이상 소요 — 타임아웃 빈도 감소가 extraction 품질 향상으로 이어지는지 확인 필요
- 향후 개선: 진행률 표시 기능 (chunk 처리 카운터) 추가 고려
