# Hermes 메모리 프로바이더 아키텍처 비교 분석

> hyuncello_kg vs 번들 8개 프로바이더 구조적 인사이트  
> 작성일: 2026-06-10

---

## 1. 프로바이더별 아키텍처 요약

### 1.1 Holographic (local SQLite + HRR)

| 항목 | 내용 |
|------|------|
| **스토리지** | SQLite (facts, entities, fact_entities 테이블) + FTS5 가상테이블 + memory_banks (HRR 벡터) |
| **리트리벌** | 3단계 하이브리드: FTS5(0.4) → Jaccard 리랭크(0.3) → HRR compositional(0.3) + trust 가중 + temporal decay |
| **Entity Resolution** | 대문자 시작 패턴(`[A-Z][a-z]+`), 따옴표 내 구문, "aka" 패턴 → `entities` 테이블 + `fact_entities` 조인 |
| **자동 추출** | `on_session_end`에서 영어 정규식 패턴 매칭 (prefer/like/decided 등). 기본 off (`auto_extract: false`) |
| **Trust/Scoring** | 0~1 trust_score, fact_feedback 툴로 helpful(+0.05)/unhelpful(-0.10) 조정. retrieval_count/helpful_count 추적 |
| **Prefetch** | prefetch()에서 즉시 search 실행 (동기, 백그라운드 없음). queue_prefetch 미구현 |
| **에러 처리** | try-except 래핑. Circuit Breaker 없음 |
| **한국어** | ❌ 전혀 지원 안함 (영어 정규식 패턴만) |
| **concurrent** | threading.RLock으로 SQLite 보호. 백그라운드 스레드 없음 |
| **Context 최적화** | prefetch 결과 최대 5개 항목, 각 항목 trust 포함 |

### 1.2 Hindsight (Cloud/Local Embedded/External, Vectorize)

| 항목 | 내용 |
|------|------|
| **스토리지** | Cloud: Vectorize.io API / Local: HindsightEmbedded (로컬 벡터DB) |
| **리트리벌** | arecall(벡터+키워드 하이브리드, budget 조절: low/mid/high) / areflect(합성) |
| **Entity Resolution** | 서버 사이드 (Hindsight가 observation 레이어에서 자동 중복제거/증거 통합) |
| **자동 추출** | aretain — 서버에서 LLM 기반 fact 추출. retain_every_n_turns 설정. async 모드 지원 |
| **Trust/Scoring** | 서버 사이드 (observation = 통합/중복제거 레이어, world/experience = 원본 증거). recall_types로 필터 |
| **Prefetch** | queue_prefetch → 백그라운드 스레드 (3초 join). recall/reflect 메서드 선택 가능 |
| **에러 처리** | 임베디드 데몬 연결 실패 시 1회 재시도. atexit 훅으로 writer 드레인. writer 루프에 task_done() |
| **한국어** | ⚠️ 간접 지원 (LLM이 처리하므로 가능하지만, 쿼리 전처리 없음) |
| **concurrent** | _shutting_down Event + _retain_queue (thread-safe) + 단일 writer 스레드 (serial retain). atexit 안전 |
| **Context 최적화** | recall_max_tokens(기본 4096), recall_max_input_chars(기본 800), recall_prompt_preamble 커스텀 |

### 1.3 Honcho (Cloud, Dialectic Reasoning)

| 항목 | 내용 |
|------|------|
| **스토리지** | Honcho Cloud API (서버 관리) |
| **리트리벌** | context(user representation + card) / dialectic(다단계 추론, depth 1~3) |
| **Entity Resolution** | 서버 사이드 (peer 기반 모델) |
| **자동 추출** | 서버가 세션 메시지에서 자동 추출. dialectic prewarm이 "사용자 요약" 쿼리로 시작 |
| **Trust/Scoring** | 서버 사이드 (representation/card 시스템). dialectic_empty_streak로 빈 응답 추적 |
| **Prefetch** | context prewarm + dialectic prewarm (백그라운드 스레드). _dialectic_cadence로 N턴마다 실행. _context_cadence로 빈도 조절 |
| **에러 처리** | _start_session_init_background (데몬 스레드, fail-open). _init_lock으로 경쟁 방지. Import 오류 시 조용히 비활성화 |
| **한국어** | ⚠️ 간접 (LLM이 처리) |
| **concurrent** | _init_lock, _prefetch_lock. 백그라운드 초기화 (wait_timeout으로 선택적 대기). tools 모드에서 lazy init |
| **Context 최적화** | recall_mode(context/tools/hybrid). dialectic_depth 조절(1~3). reasoning_level_cap. cost-awareness 설정(injectionFrequency, contextCadence, dialecticCadence) |

### 1.4 Mem0 (Cloud, Server-side Extraction)

| 항목 | 내용 |
|------|------|
| **스토리지** | Mem0 Platform API (클라우드) |
| **리트리벌** | 벡터 유사도 + 옵션 rerank. profile()은 전체 메모리 조회 |
| **Entity Resolution** | 서버 사이드 (자동 중복제거/통합) |
| **자동 추출** | add() 시 서버에서 LLM 기반 fact 추출 + 중복제거. sync_turn에서 메시지 전송 |
| **Trust/Scoring** | ❌ 명시적 trust 없음 (유사도 기반) |
| **Prefetch** | queue_prefetch → 백그라운드 스레드 (3초 join). profile + search 병렬 |
| **에러 처리** | ✅ Circuit Breaker (threshold=5, cooldown=120s). _is_breaker_open(), _record_success(), _record_failure() |
| **한국어** | ⚠️ 간접 (LLM이 처리) |
| **concurrent** | _client_lock (thread-safe lazy init). _prefetch_lock. _sync_thread |
| **Context 최적화** | prefetch 결과 최대 5개. profile은 턴 1 또는 빈도에 따라 |

### 1.5 ByteRover (CLI-based, Hierarchical Context Tree)

| 항목 | 내용 |
|------|------|
| **스토리지** | 로컬 파일시스템 (brv context tree) + 옵션 클라우드 동기화 |
| **리트리벌** | brv query (fuzzy text → LLM 검색). 계층적 컨텍스트 트리 |
| **Entity Resolution** | ❌ 명시적 없음 (brv가 내부 처리) |
| **자동 추출** | sync_turn → brv curate (LLM이 자동 분류/조직화). on_session_end에서 전체 세션 curate |
| **Trust/Scoring** | ❌ 없음 |
| **Prefetch** | queue_prefetch → 백그라운드 스레드 (5초 join). brv query |
| **에러 처리** | ❌ Circuit Breaker 없음. subprocess timeout, FileNotFoundError 처리 |
| **한국어** | ❌ CLI 기반, 한국어 처리 불명 |
| **concurrent** | _sync_thread. _cached_brv_path (thread-safe 캐시) |
| **Context 최적화** | _MIN_QUERY_LEN=10, _MIN_OUTPUT_LEN=20 필터 |

### 1.6 OpenViking (Cloud/Local, Context DB)

| 항목 | 내용 |
|------|------|
| **스토리지** | OpenViking 서버 (viking:// URI 스킴, 계층적 파일시스템 + 벡터 인덱스) |
| **리트리벌** | /api/v1/search/find (벡터 + 키워드 하이브리드). memories/resources/skills 3카테고리 |
| **Entity Resolution** | 서버 사이드 (6개 카테고리 자동 추출: profile, preferences, entities, events, cases, patterns) |
| **자동 추출** | sync_turn → 세션 메시지 전송. on_session_end → commit (서버에서 메모리 추출 트리거) |
| **Trust/Scoring** | search score (0~1). 카테고리 기반 분류 (preference/entity/event/case/pattern) |
| **Prefetch** | queue_prefetch → 백그라운드 스레드 (3초 join). top_k=5 |
| **에러 처리** | ❌ Circuit Breaker 없음. health() 체크는 initialize에서만 |
| **한국어** | ⚠️ 간접 (서버 LLM이 처리) |
| **concurrent** | _prefetch_lock, _sync_thread (이전 동기 대기 후 시작). atexit 안전장치 |
| **Context 최적화** | viking_read에 level (abstract/overview/full) + truncation (abstract 1200자, overview 4000자, full 8000자) |

### 1.7 RetainDB (Cloud, Durable Queue)

| 항목 | 내용 |
|------|------|
| **스토리지** | RetainDB Cloud API + 로컬 SQLite write-behind 큐 (crash-safe) |
| **리트리벌** | query_context (세션 컨텍스트) + search (시맨틱) + profile. _build_overlay로 중복제거 |
| **Entity Resolution** | 서버 사이드. _build_overlay에서 _norm() 정규화로 로컬 중복제거 |
| **자동 추출** | sync_turn → _WriteQueue (SQLite-backed) → 비동기 ingest. on_memory_write 미러링 |
| **Trust/Scoring** | importance 파라미터 (기본 0.7). memory_type (factual 등). agent self-model |
| **Prefetch** | queue_prefetch → 3개 병렬 스레드 (context + dialectic + agent_model). thread accumulation 방지 (이전 스레드 join) |
| **에러 처리** | _WriteQueue: 실패 시 last_error 기록 + 2초 후 재시도. shutdown 시 큐 드레인. 크래시 후 재시작 시 pending_rows 재생 |
| **한국어** | ⚠️ 간접 (서버 LLM이 처리) |
| **concurrent** | _lock (threading.Lock). _prefetch_threads 리스트 관리. _WriteQueue 전용 writer 스레드 + SQLite thread-local 커넥션 캐시 |
| **Context 최적화** | _compact() 320자 제한. _reasoning_level() 쿼리 길이 기반 (120자↓ low, 400자↓ medium, 그외 high) |

### 1.8 Supermemory (Cloud, Multi-Container)

| 항목 | 내용 |
|------|------|
| **스토리지** | Supermemory Cloud API (container_tag으로 네임스페이스 분리) |
| **리트리벌** | search_memories (벡터 + 옵션 rerank). get_profile (static + dynamic + search). entity_context 지원 |
| **Entity Resolution** | 서버 사이드. _detect_category()로 자동 분류 |
| **자동 추출** | sync_turn → _session_turns 버퍼링. on_session_end → ingest_conversation (전체 세션). on_session_switch에서 이전 세션 flush |
| **Trust/Scoring** | similarity 점수 (0~1 → 100% 변환). static vs dynamic 메모리 분리 |
| **Prefetch** | prefetch() 동기 실행 (profile + search). auto_recall 설정. profile_frequency (N턴마다) |
| **에러 처리** | ❌ Circuit Breaker 없음. HTTPError / Exception try-except |
| **한국어** | ⚠️ 간접 (서버 LLM이 처리) |
| **concurrent** | _prefetch_lock, _sync_thread, _write_thread (순차 실행). on_session_switch에서 이전 세션 flush |
| **Context 최적화** | _DEFAULT_MAX_RECALL_RESULTS. _clean_text_for_capture(). _clamp_entity_context(). multi-container로 관심사 분리 |

---

## 2. hyuncello_kg 현재 구현 요약

| 항목 | 내용 |
|------|------|
| **스토리지** | GraphML (로컬 파일) + VectorDB (KURE-v1/bge-m3) + FTS5. NetworkX 그래프 (메모리 내) |
| **리트리벌** | triple_query_sync: Vector(0.4) + KG N-hop(0.3) + Keyword FTS5(0.3) → RRF 병합. Multi-query 변형 3개 |
| **Entity Resolution** | 대소문자/하이픈/대괄호 정규화. _find_node_by_entity_id (LightRAG 정수 node_id 대응). origins 필드로 다중 출처 추적 |
| **자동 추출** | sync_turn: MeCab(2ms) → LLM 폴백(GLM-5.1-Instant, 1~2초). _insert_entities 품질 게이트 (한국어 조사/어미/블랙리스트/길이/confidence≥0.7) |
| **Trust/Scoring** | confidence 필드 (0~1, 기본 0.6). confidence_reason. factcheck 툴로 조회. kg_factcheck으로 출처/신뢰도 검증 |
| **Prefetch** | on_turn_start → _start_prefetch_thread (백그라운드). 첫 턴 2초, 이후 1.5초 join. _refine_query (MeCab + 불용어 제거) + 3개 변형 |
| **에러 처리** | ✅ Circuit Breaker (max_failures=5, cooldown=120s). record_success/record_failure |
| **한국어** | ✅✅ 전문 지원. MeCab/Kiwi 자동 폴백. 한국어 불용어 200+ 항목. _HADA_PATTERN, _KOR_NOISE_RE, _GENERIC_NOUN_BLACKLIST. 이슈 ID 정규식(SW2-\\d+ 등) |
| **concurrent** | _prefetch_lock, _sync_thread, _shutdown_flag. on_session_end에서 스레드 join. 핫리로드: sys.modules 캐시 무효화 |
| **Context 최적화** | prefetch 결과 최대 6개 항목 × 200자. _EXTRACT_MAX_CHARS=1500 (LLM 입력). 짧은 메시지(<5자) 스킵 |

---

## 3. 구조적 비교표

### 3.1 스토리지 백엔드

| 프로바이더 | 로컬 | 클라우드 | 그래프 | 벡터 | FTS |
|-----------|------|---------|--------|------|-----|
| **holographic** | ✅ SQLite | ❌ | ❌ (HRR 대체) | ✅ HRR (numpy) | ✅ FTS5 |
| **hindsight** | ✅ (embedded) | ✅ Vectorize | ❌ | ✅ | ✅ (서버) |
| **honcho** | ❌ | ✅ Honcho | ❌ | ✅ (서버) | ❌ |
| **mem0** | ❌ | ✅ Mem0 | ❌ | ✅ (서버) | ❌ |
| **byterover** | ✅ (파일) | ✅ (옵션) | ❌ | ❌ | ❌ |
| **openviking** | ✅ (옵션) | ✅ | ❌ | ✅ (서버) | ✅ (서버) |
| **retaindb** | ✅ (queue) | ✅ | ❌ | ✅ (서버) | ❌ |
| **supermemory** | ❌ | ✅ | ❌ | ✅ (서버) | ❌ |
| **hyuncello_kg** | ✅ GraphML | ❌ | ✅ NetworkX | ✅ KURE-v1/bge-m3 | ✅ FTS5 |

> **hyuncello_kg만의 유일성**: 유일하게 **로컬 그래프(NetworkX)** + **로컬 벡터** + **FTS5** 3중 하이브리드. 다른 프로바이더는 그래프 기능이 없거나 서버에 의존.

### 3.2 리트리벌 전략

| 프로바이더 | 키워드 | 벡터 | 그래프 | 하이브리드 | Rerank | 다중전략 |
|-----------|--------|------|--------|-----------|--------|---------|
| **holographic** | ✅ FTS5 | ✅ HRR | ❌ | ✅ FTS+Jaccard+HRR | ❌ | probe/related/reason/contradict |
| **hindsight** | ✅ | ✅ | ❌ | ✅ recall+reflect | ❌ | recall/reflect/budget |
| **honcho** | ❌ | ❌ | ❌ | ❌ | ❌ | context/dialectic(depth) |
| **mem0** | ⚠️ (옵션) | ✅ | ❌ | ⚠️ | ✅ rerank | profile/search/conclude |
| **byterover** | ✅ fuzzy | ✅ (brv) | ❌ | ❌ | ❌ | query/curate |
| **openviking** | ✅ | ✅ | ❌ | ✅ | ❌ | search/read/browse |
| **retaindb** | ✅ | ✅ | ❌ | ✅ | ❌ | context/dialectic/profile |
| **supermemory** | ✅ | ✅ | ❌ | ⚠️ | ✅ | search/profile/store |
| **hyuncello_kg** | ✅ FTS5 | ✅ KURE-v1 | ✅ N-hop | ✅ RRF(3-way) | ❌ | search/insert/factcheck |

> **hyuncello_kg 우위**: 유일한 **그래프 N-hop** 검색 + **RRF 3-way 병합**. holographic의 HRR compositional은 흥미로운 대안.

### 3.3 자동 추출 파이프라인

| 프로바이더 | 추출 방식 | 언어 | 속도 | 품질 게이트 |
|-----------|----------|------|------|------------|
| **holographic** | 영어 정규식 | ❌ 영어만 | 즉시 | ❌ |
| **hindsight** | 서버 LLM | ⚠️ | API 의존 | 서버 사이드 |
| **honcho** | 서버 | ⚠️ | API 의존 | 서버 사이드 |
| **mem0** | 서버 LLM | ⚠️ | API 의존 | 서버 사이드 |
| **byterover** | brv curate (LLM) | ⚠️ | 120s 타임아웃 | brv 내부 |
| **openviking** | 서버 (6카테고리) | ⚠️ | API 의존 | 서버 사이드 |
| **retaindb** | 서버 | ⚠️ | 비동기 큐 | 서버 사이드 |
| **supermemory** | 서버 | ⚠️ | API 의존 | 서버 사이드 |
| **hyuncello_kg** | MeCab(2ms)→LLM폴백 | ✅ 한국어 전문 | 2ms~2s | ✅ 10단계 게이트 |

> **hyuncello_kg 압도적 우위**: 유일한 **오프라인 자동 추출** + **한국어 전문** + **10단계 품질 게이트**. 다른 프로바이더는 모두 서버에 의존.

### 3.4 Prefetch + 캐싱 전략

| 프로바이더 | 백그라운드 | Join 타임아웃 | 쿼리 전처리 | 캐싱 |
|-----------|-----------|--------------|------------|------|
| **holographic** | ❌ 동기 | N/A | ❌ | ❌ |
| **hindsight** | ✅ | 3s | recall_max_input_chars(800) 자르기 | ❌ |
| **honcho** | ✅ (prewarm) | 0.1s (init) | ❌ | ❌ |
| **mem0** | ✅ | 3s | ❌ | ❌ |
| **byterover** | ✅ | 5s | _MIN_QUERY_LEN=10 | ❌ |
| **openviking** | ✅ | 3s | ❌ | ❌ |
| **retaindb** | ✅ (3병렬) | 2s | _reasoning_level (쿼리길이) | ❌ |
| **supermemory** | ❌ 동기 | N/A | ❌ | ❌ |
| **hyuncello_kg** | ✅ | 첫턴 2s/이후 1.5s | ✅ MeCab 정제 + Multi-query 3변형 | ✅ graph_search 캐시 (invalidate) |

> **hyuncello_kg 우위**: 가장 정교한 **쿼리 전처리** + 유일한 **캐시 무효화** 메커니즘.

### 3.5 에러 처리 / 복원력

| 프로바이더 | Circuit Breaker | Write 큐 | atexit | 재시도 | 크래시 복구 |
|-----------|----------------|----------|--------|--------|------------|
| **holographic** | ❌ | ❌ | ❌ | ❌ | ❌ |
| **hindsight** | ❌ | ✅ _retain_queue | ✅ | ✅ (embedded 1회) | ✅ (writer 드레인) |
| **honcho** | ❌ | ❌ | ❌ | ❌ (fail-open) | ❌ |
| **mem0** | ✅ (5/120s) | ❌ | ❌ | ❌ | ❌ |
| **byterover** | ❌ | ❌ | ❌ | ❌ (캐시 리셋) | ❌ |
| **openviking** | ❌ | ❌ | ✅ | ❌ | ❌ |
| **retaindb** | ❌ | ✅ SQLite | ❌ | ✅ (2초 후) | ✅ (pending_rows 재생) |
| **supermemory** | ❌ | ❌ | ❌ | ❌ | ❌ |
| **hyuncello_kg** | ✅ (5/120s) | ❌ | ❌ | ❌ | ⚠️ (on_session_end save) |

### 3.6 한국어/다국어 지원

| 프로바이더 | 한국어 전문 | 다국어 | 형태소 분석 | 불용어 | 조사/어미 필터 |
|-----------|-----------|--------|-----------|--------|-------------|
| **holographic** | ❌ | ❌ | ❌ | ❌ | ❌ |
| **hindsight** | ⚠️ | ⚠️ | ❌ | ❌ | ❌ |
| **honcho** | ⚠️ | ⚠️ | ❌ | ❌ | ❌ |
| **mem0** | ⚠️ | ⚠️ | ❌ | ❌ | ❌ |
| **byterover** | ❌ | ❌ | ❌ | ❌ | ❌ |
| **openviking** | ⚠️ | ⚠️ | ❌ | ❌ | ❌ |
| **retaindb** | ⚠️ | ⚠️ | ❌ | ❌ | ❌ |
| **supermemory** | ⚠️ | ⚠️ | ❌ | ❌ | ❌ |
| **hyuncello_kg** | ✅✅ | ⚠️ | ✅ MeCab/Kiwi | ✅ 200+ 항목 | ✅ _KOR_NOISE_RE |

> **hyuncello_kg 유일**: 번들 중 **유일하게** 한국어 형태소 분석 기반 추출/정제 수행.

---

## 4. hyuncello_kg가 이미 갖춘 것 (번들 대비 우위)

1. **3-way 하이브리드 리트리벌** — Vector + KG N-hop + FTS5 → RRF 병합 (번들에 그래프 검색 없음)
2. **한국어 전문 파이프라인** — MeCab/Kiwi 폴백, 200+ 불용어, 조사/어미 정규식, ~하다 패턴
3. **오프라인 자동 추출** — MeCab(2ms) → LLM 폴백 (서버 의존 없음)
4. **10단계 품질 게이트** — 길이/타입/confidence/블랙리스트/조사/숫자/네비게이션/날짜
5. **Circuit Breaker** — mem0과 함께 유이하게 구현
6. **Multi-query 변형** — 3개 쿼리 변형으로 리콜 향상 (번들에 없음)
7. **factcheck 툴** — 출처/신뢰도 검증 (번들에 유사 기능 없음)
8. **캐시 무효화** — insert/update 시 graph_search 캐시 무효화
9. **핫리로드** — sys.modules 캐시 삭제로 코드 변경 즉시 반영
10. **LightRAG 호환** — 정수 node_id + entity_id 속성 대응

---

## 5. hyuncello_kg가 놓치고 있는 것 (번들에만 있는 기능)

### 5.1 🔴 Critical (번들 2개 이상이 갖춘 기능)

| # | 기능 | 갖춘 프로바이더 | 설명 |
|---|------|----------------|------|
| C1 | **Write-behind 큐** | hindsight, retaindb | SQLite-backed 비동기 쓰기 큐. 크래시 후 복구, pending 재생. hyuncello_kg는 직접 GraphML write → 크래시 시 데이터 손실 위험 |
| C2 | **on_session_end flush** | hindsight, retaindb, supermemory, openviking | 세션 종료 시 전체 대화 요약/추출. hyuncello_kg는 개별 엔티티만 삽입, 세션 레벨 요약 없음 |
| C3 | **atexit 안전장치** | hindsight, openviking | 프로세스 비정상 종료 시 백그라운드 작업 드레인. hyuncello_kg는 shutdown()만 있음 |
| C4 | **임베디드/오프라인 데몬 재시도** | hindsight | 연결 끊기면 자동 감지 + 1회 재시도. hyuncello_kg는 Circuit Breaker만 있고 재연결 없음 |

### 5.2 🟡 Important (특정 프로바이더의 독보적 기능)

| # | 기능 | 프로바이더 | 설명 |
|---|------|----------|------|
| I1 | **HRR compositional 검색** | holographic | probe: 엔티티 언바인딩으로 구조적 검색. reason: 다중 엔티티 동시 검색. contradict: 모순 탐지. hyuncello_kg의 N-hop은 토폴로지 기반이라 의미적 관계 탐지 약함 |
| I2 | **Dialectic reasoning** | honcho, retaindb | 다단계 추론(depth 1~3)으로 사용자 합성. hyuncello_kg는 벡터+그래프만으로 추론 없음 |
| I3 | **Trust 피드백 루프** | holographic | fact_feedback 툴로 helpful/unhelpful 평가 → trust_score 자동 조정. hyuncello_kg의 confidence는 삽입 시 고정 |
| I4 | **Temporal decay** | holographic | 시간 경과에 따른 관련성 감소 (half-life 설정). hyuncello_kg는 모든 팩트 동등 |
| I5 | **Context budget/cadence** | honcho, hindsight | injectionFrequency, contextCadence, dialecticCadence로 턴마다 주입 빈도/비용 제어. hyuncello_kg는 매턴 무조건 주입 |
| I6 | **Agent self-model** | retaindb | persona, persistent_instructions, working_style. hyuncello_kg는 에이전트 자체 모델 없음 |
| I7 | **Multi-container 네임스페이스** | supermemory | container_tag으로 관심사 분리. hyuncello_kg는 단일 그래프 |
| I8 | **파일 업로드/인제스트** | retaindb, openviking | PDF/문서 → 자동 인덱싱. hyuncello_kg는 knowledge-pipeline에 의존 |
| I9 | **Session switch flush** | supermemory | 세션 전환 시 이전 세션 자동 flush. hyuncello_kg는 on_session_end에서 save만 |
| I10 | **on_memory_write 미러링** | holographic, retaindb, supermemory, openviking | 내장 memory 시스템 쓰기 시 자동 반영. hyuncello_kg는 LLM 추출만 |

### 5.3 🟢 Nice-to-have

| # | 기능 | 프로바이더 | 설명 |
|---|------|----------|------|
| N1 | **Reasoning level 자동 조절** | retaindb | 쿼리 길이에 따라 low/medium/high. hyuncello_kg는 항상 동일 |
| N2 | **Contradict 탐지** | holographic | 모순되는 팩트 자동 발견. hyuncello_kg에 개념적으로 유용 |
| N3 | **Auto client upgrade** | hindsight | 클라이언트 버전 체크 + 자동 업그레이드. hyuncello_kg는 triple_query 수동 관리 |
| N4 | **WAL fallback** | holographic | NFS/SMB 마운트에서 WAL → journal 자동 전환. hyuncello_kg의 GraphML은 파일 락 없음 |
| N5 | **Content level 읽기** | openviking | abstract(1200자)/overview(4000자)/full(8000자). hyuncello_kg는 항상 동일 깊이 |
| N6 | **키블 케밥 별칭** | supermemory | supermemory_store ↔ supermemory-save. hyuncello_kg 툴은 영어 이름만 |

---

## 6. hyuncello_kg가 번들보다 나은 것

| 항목 | 이유 |
|------|------|
| **오프라인 100% 동작** | 클라우드 의존 없이 완전 로컬. 번들 8개 중 6개가 클라우드 필수 |
| **그래프 구조 활용** | N-hop 탐색, factcheck, relation 추적. 번들에 그래프 기반 프로바이더 없음 |
| **한국어 특화** | MeCab/Kiwi + 한국어 불용어 + 조사/어미 필터. 번들 중 전무 |
| **비용 제로** | API 키 불필요. LLM 호출도 GLM-5.1-Instant(저비용)만 |
| **품질 게이트** | 10단계 검증. 번들 중 가장 엄격 (mem0/retaindb는 서버에 위임) |
| **Multi-query** | 3개 쿼리 변형. holographic의 HRR은 다른 방식이지만, 키워드/벡터 기반 리콜 향상은 hyuncello_kg가 더 직관적 |
| **핫리로드** | sys.modules 무효화. 번들 중 유일 |
| **3-way RRF** | Vector+KG+FTS5 → RRF. holographic은 FTS+Jaccard+HRR이지만 그래프 없음 |
| **엔티티 origins 추적** | 다중 출처 기록. holographic은 단일 링크, 번들은 서버에 위임 |

---

## 7. 구체적 개선 포인트 (코드 레벨)

### 🔴 P0 — 데이터 안전성 (즉시 개선 필요)

#### 7.1 Write-behind 큐 도입
```
# 현재: sync_turn에서 직접 insert_entity → 크래시 시 손실
# 개선: SQLite-backed _WriteQueue 패턴 (RetainDB 방식)
class _KGWriteQueue:
    """SQLite-backed async write queue. Survives crashes."""
    def __init__(self, kg_client, db_path):
        self._kg = kg_client
        self._db_path = db_path
        self._q = queue.Queue()
        self._thread = threading.Thread(target=self._loop, daemon=True)
        self._init_db()  # CREATE TABLE pending (id, operation, payload_json, created_at, last_error)
        self._thread.start()
        # Replay pending rows from previous crash
        for row in self._pending_rows():
            self._q.put(row)
    
    def enqueue_insert_entity(self, name, etype, desc, origin):
        row_id = self._insert_pending("insert_entity", {name, etype, desc, origin})
        self._q.put((row_id, "insert_entity", kwargs))
    
    def _flush_row(self, row_id, operation, kwargs):
        try:
            self._kg.insert_entity(**kwargs)
            self._delete_pending(row_id)
        except Exception as exc:
            self._update_error(row_id, str(exc))
            time.sleep(2)  # RetainDB 패턴
```

#### 7.2 atexit 안전장치
```python
# 현재: shutdown()만 있음 → 비정상 종료 시 백그라운드 작업 손실
# 개선: Hindsight 패턴
def initialize(self, session_id, **kwargs):
    ...
    self._atexit_registered = False
    self._register_atexit()

def _register_atexit(self):
    if self._atexit_registered:
        return
    self._atexit_registered = True
    atexit.register(self._atexit_shutdown)

def _atexit_shutdown(self):
    if self._shutdown_flag:
        return
    try:
        self.shutdown()
    except Exception as exc:
        logger.debug("KG atexit shutdown failed: %s", exc)
```

#### 7.3 on_session_end 전체 세션 요약
```python
# 현재: on_session_end에서 save()만
# 개선: 세션 레벨 요약 노드 삽입 (Supermemory/RetainDB 패턴)
def on_session_end(self, messages, **kwargs):
    # 기존: 백그라운드 스레드 대기 + save
    ...
    # 추가: 세션 요약 노드
    if messages and len(messages) >= 4:
        summary = self._summarize_session(messages)
        if summary:
            self._kg.insert_entity(
                f"session:{self._session_id[:8]}",
                "session_summary",
                summary[:500],
                origin="hermes_session"
            )
    self._kg.save()
```

### 🟡 P1 — 검색 품질 향상

#### 7.4 HRR-style compositional 검색 추가
```
# holographic의 probe/reason/contradict를 KG 버전으로
# kg_search에 mode 파라미터 추가
"parameters": {
    "query": {"type": "string"},
    "top_k": {"type": "integer", "default": 10},
    "mode": {"type": "string", "enum": ["search", "probe", "related", "contradict"]}
}

# probe: 특정 엔티티의 모든 관계 + 속성 조회 (기존 factcheck를 확장)
# related: 두 엔티티 간의 최단 경로 + 중간 노드
# contradict: 같은 엔티티에 대한 상충되는 정보 탐지 (confidence 낮은 것들)
```

#### 7.5 Temporal decay 도입
```python
# 현재: 모든 팩트의 confidence가 고정
# 개선: holographic 패턴
_DECAY_HALF_LIFE_DAYS = 90  # 90일 반감기

def _temporal_decay(self, created_at: int) -> float:
    """시간 경과에 따른 관련성 감소"""
    if self._config.get("temporal_decay", False):
        age_days = (time.time() - created_at) / 86400
        return 0.5 ** (age_days / self._DECAY_HALF_LIFE_DAYS)
    return 1.0

# search 결과에 decay 적용: score *= _temporal_decay(created_at)
```

#### 7.6 Trust 피드백 루프
```python
# 현재: confidence는 삽입 시 고정 (0.6)
# 개선: holographic의 fact_feedback 패턴

# kg_search 결과 사용 후 피드백
kg_feedback = {
    "name": "kg_feedback",
    "description": "검색 결과 평가 — 정확하면 helpful, 부정확하면 unhelpful",
    "parameters": {
        "entity_name": {"type": "string"},
        "action": {"type": "string", "enum": ["helpful", "unhelpful"]}
    }
}

# helpful: confidence += 0.05 (최대 1.0)
# unhelpful: confidence -= 0.10 (최소 0.0)
# retrieval_count += 1
```

### 🟡 P2 — Context 최적화

#### 7.7 Context budget / cadence 제어
```python
# 현재: 매턴 무조건 prefetch 결과 주입
# 개선: Honcho 패턴
# hyuncello_kg.json 설정 추가:
{
    "injection_cadence": 1,     # N턴마다 prefetch 주입 (1=매턴)
    "context_budget": "mid",     # low(3개)/mid(6개)/high(12개)
    "skip_subagent": true        # 서브에이전트/cron에서 스킵
}

# prefetch()에서:
budget_map = {"low": 3, "mid": 6, "high": 12}
max_items = budget_map.get(self._config.get("context_budget", "mid"), 6)
if self._turn_count % self._config.get("injection_cadence", 1) != 0:
    return ""  # 이번 턴은 스킵
```

#### 7.8 Content level 읽기 (OpenViking 패턴)
```python
# kg_search에 level 파라미터 추가
"level": {
    "type": "string",
    "enum": ["brief", "normal", "detailed"],
    "default": "normal"
}
# brief: 엔티티 이름 + 타입만 (120자)
# normal: 이름 + 설명 (기존, 200자)
# detailed: 이름 + 설명 + 관계 전체 (500자)
```

#### 7.9 Reasoning level 자동 조절
```python
# RetainDB 패턴: 쿼리 길이에 따라 검색 깊이 조절
def _reasoning_level(self, query: str) -> str:
    n = len(query)
    if n < 40:
        return "low"    # N-hop=1, top_k=3
    if n < 200:
        return "medium"  # N-hop=2, top_k=6
    return "high"        # N-hop=3, top_k=12
```

### 🟢 P3 — 사용성/운영

#### 7.10 on_memory_write 보강
```python
# 현재: LLM 추출만 → 실패 시 memory:접두어 노드
# 개선: MeCab 1차 + LLM 2차 (sync_turn과 동일한 파이프라인)
def on_memory_write(self, action, target, content, metadata=None, **kwargs):
    if action in ("add", "replace") and target in ("user", "memory"):
        # 1차: MeCab (빠름)
        entities = self._extract_entities_mecab(content, "")
        # 2차: 빈 결과면 LLM
        if not entities:
            entities = self._extract_entities_llm(content, "")
        if entities:
            self._insert_entities(entities, source="hermes_memory")
```

#### 7.11 키블 별칭 (Supermemory 패턴)
```python
# kg_search ↔ kg-search
# kg_insert ↔ kg-insert  
# kg_factcheck ↔ kg-factcheck
_TOOL_ALIASES = {
    "kg-search": "kg_search",
    "kg-insert": "kg_insert",
    "kg-factcheck": "kg_factcheck",
}

def handle_tool_call(self, tool_name, args, **kwargs):
    tool_name = _TOOL_ALIASES.get(tool_name, tool_name)
    ...
```

#### 7.12 세션 스위치 flush
```python
# 현재: on_session_end에서 save만
# 개선: Supermemory의 on_session_switch 패턴
def on_session_switch(self, new_session_id, **kwargs):
    # 이전 세션 flush
    if self._sync_thread and self._sync_thread.is_alive():
        self._sync_thread.join(timeout=10.0)
    self._kg.save()
    # 새 세션 준비
    self._session_id = new_session_id
    self._first_turn = True
    self._prefetch_result = ""
```

#### 7.13 WAL/journal 자동 전환
```python
# holographic 패턴: GraphML 파일 저장 시 안전장치
def save(self) -> bool:
    G = self.get_graph()
    gpath = self._graph_path
    # 원자적 쓰기: 임시 파일 → rename
    tmp_path = gpath.with_suffix('.graphml.tmp')
    try:
        nx.write_graphml(G, str(tmp_path))
        tmp_path.replace(gpath)  # atomic on POSIX
    except Exception as e:
        logger.error(f"KG 저장 실패: {e}")
        if tmp_path.exists():
            tmp_path.unlink()  # 정리
        return False
    return True
```

#### 7.14 Concurrency 개선: Thread pool
```python
# 현재: _prefetch_thread, _sync_thread 각각 관리
# 개선: concurrent.futures.ThreadPoolExecutor (RetainDB 패턴)
from concurrent.futures import ThreadPoolExecutor

class HyuncelloKGMemoryProvider:
    def __init__(self):
        self._executor = ThreadPoolExecutor(max_workers=2, thread_name_prefix="kg-")
    
    def queue_prefetch(self, query, **kwargs):
        self._prefetch_future = self._executor.submit(self._do_prefetch, query)
    
    def prefetch(self, query, **kwargs):
        if self._prefetch_future and not self._prefetch_future.done():
            try:
                self._prefetch_future.result(timeout=_WARM_JOIN_TIMEOUT)
            except Exception:
                pass
        ...
```

---

## 8. 요약: 우선순위별 개선 로드맵

| 우선순위 | 항목 | 영향 | 난이도 |
|---------|------|------|--------|
| **P0** | 7.1 Write-behind 큐 | 🔴 데이터 손실 방지 | 중 |
| **P0** | 7.2 atexit 안전장치 | 🔴 비정상 종료 보호 | 낮음 |
| **P0** | 7.13 원자적 GraphML 저장 | 🔴 파일 손상 방지 | 낮음 |
| **P1** | 7.5 Temporal decay | 🟡 검색 품질 향상 | 낮음 |
| **P1** | 7.6 Trust 피드백 | 🟡 신뢰도 진화 | 낮음 |
| **P1** | 7.4 Compositional 검색 | 🟡 검색 표현력 | 중 |
| **P2** | 7.7 Context budget/cadence | 🟡 토큰 절약 | 낮음 |
| **P2** | 7.9 Reasoning level | 🟡 검색 효율 | 낮음 |
| **P2** | 7.8 Content level | 🟢 사용성 | 낮음 |
| **P3** | 7.3 on_session_end 요약 | 🟢 장기 기억 | 중 |
| **P3** | 7.10 on_memory_write 보강 | 🟢 메모리 연동 | 낮음 |
| **P3** | 7.11 키블 별칭 | 🟢 사용성 | 낮음 |
| **P3** | 7.12 세션 스위치 flush | 🟢 안정성 | 낮음 |
| **P3** | 7.14 Thread pool | 🟢 코드 품질 | 낮음 |

> **P0 3개(7.1, 7.2, 7.13)는 "더 쫀쫀하게"의 핵심** — 현재 hyuncello_kg의 가장 큰 약점은 데이터 안전성. 번들 8개 중 hindsight/retaindb가 이미 해결한 문제.
> 
> **P1 3개(7.4, 7.5, 7.6)는 검색 품질** — holographic의 HRR compositional + trust 피드백 + temporal decay를 KG 버전으로 이식.
> 
> **P2 3개(7.7, 7.8, 7.9)는 context 최적화** — 번들이 이미 적용한 토큰 절약/적응형 깊이 전략을 hyuncello_kg에 적용.
