# Ingest 성능 경험

> 48,862 Slack 메시지 전체 ingest 성능 개선 과정

## 성능 변화

| 단계 | 소요 시간 | 비용 (자체 서버) | 비고 |
|------|-----------|-----------------|------|
| 초기 (Python 모노리식) | ~9시간 | — | NER 3-tier 순차, 개별 upsert |
| Go 재작성 + LLM 전환 | ~3시간 | — | LLM 순차, 개별 upsert |
| Batch upsert (UNWIND+MERGE) | ~30분 | ~$0.5 | 1000 배치, NER pre-filter |

**18배 빨라짐** (9시간 → 30분).

## 병목 분석 및 해결

### 1. 개별 upsert → Batch upsert (3분+ → 5초)

**문제**: 22K 노드 + 54K 엣지를 개별 `MERGE`로 처리. Neo4j 트랜잭션 오버헤드가 지배적.

**해결**: `UNWIND + MERGE` 배치 쿼리. 1000개씩 배치 처리.

```cypher
UNWIND $batch AS row
MERGE (n:Entity {id: row.id})
SET n.name = row.name, n.type = row.type, ...
```

**효과**: structured upsert 3분+ → 5초. 전체 ingest에서 약 2.5분 절약.

### 2. NER pre-filter (LLM 호출 수 절반)

**문제**: 모든 NER 힌트를 LLM에 보내서 추출. 31K 힌트 → 31K LLM 토큰 소비.

**해결**: NER은 힌트만 제공, LLM이 채택/드롭 결정. `pre-filter mode`에서 NER 노드는 KG에 삽입 안 하고 힌트만 LLM 프롬프트에 전달.

**효과**: 31K 힌트 중 ~60% 드롭, LLM 호출 토큰 절반. LLM 추출 시간 약 40% 단축.

### 3. 임베딩 batch (16개 병렬)

**문제**: chunk별 순차 임베딩 API 호출.

**해결**: 16개 chunk씩 batch 임베딩. KURE-v1 (1024dim) on vLLM.

**효과**: 20K chunk 임베딩 ~10분 → ~5분.

### 4. content_hash 기반 스킵

**문제**: 재ingest 시 모든 chunk 재임베딩.

**해결**: `content_hash` (SHA-256) 비교. 같은 chunk_id + 같은 hash면 임베딩 스킵.

**효과**: 재ingest 시 90%+ 스킵. 증분 모드에서 핵심.

## 비용 분석 (전체 20,920 chunk 기준)

### 상용 API 환산

| 모델 | Input | Output | 총비용 |
|------|-------|--------|--------|
| gpt-4o-mini | $2.08 | $3.55 | **$5.63** |
| gpt-4o | $34.56 | $59.23 | **$93.79** |
| Claude Sonnet | $41.47 | $88.85 | **$130.32** |
| 임베딩 (text-embedding-3-small) | — | — | **$0.08** |

### 자체 서버 (실제)

| 항목 | 시간 | 비용 |
|------|------|------|
| GLM-5.2-Instant (vLLM) | ~20분 | ~$0.25-0.50 |
| KURE-v1 임베딩 (vLLM) | ~10분 | ~$0.10-0.20 |
| **총 GPU 비용** | ~30분 | **~$0.35-0.70** |

## 증분 모드

```bash
# 최초 풀 ingest (watermark 설정)
hyuncello-kg ingest --source=slack --from-raw=latest

# 이후 증분 (watermark 이후 새 메시지만 처리)
hyuncello-kg ingest --source=slack --from-raw=latest --incremental
```

- 각 채널의 watermark를 Neo4j `ingest_state`에서 조회
- watermark 이후 메시지만 필터링 → chunk → LLM 추출
- 처리 후 최신 메시지 TS로 watermark 업데이트
- 일일 증분: 수백 메시지 → 수십 chunk → 1-2분, 비용 ~$0.01

## 교훈

1. **Batch가 개별보다 항상 낫다** — Neo4j에서 1000배 차이
2. **Pre-filter가 비용 절감의 핵심** — LLM 호출 전에 노이즈 제거
3. **content_hash로 재작업 방지** — 증분의 기반
4. **자체 vLLM이 압도적 저렴** — 상용 API 대비 100배+ 저렴
5. **NER + LLM 하이브리드가 LLM only보다 낫다** — NER 힌트가 LLM 놓침 방지, pre-filter로 비용 절감
