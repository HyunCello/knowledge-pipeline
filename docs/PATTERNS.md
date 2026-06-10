# 번들 메모리 프로바이더 아키텍처 패턴 분석

> 작성일: 2026-06-10  
> 대상: Hermes 번들 4종 (holographic, retaindb, hindsight, honcho)  
> 목적: hyuncello_kg에 적용할 베스트 프랙티스 도출

---

## 1. holographic — 관심사 분리

### 구조

| 파일 | 라인 | 역할 |
|------|------|------|
| `__init__.py` | 408 | MemoryProvider Adapter (ABC → 도메인 변환) |
| `store.py` | 578 | Repository: SQLite 영속화 + 엔티티 해석 + 신뢰도 관리 |
| `retrieval.py` | 593 | Strategy: 하이브리드 검색 파이프라인 |
| `holographic.py` | 200 | HRR 연산 엔진 (bind/unbind/bundle/similarity) |

### 패턴 ① Repository Pattern (store.py)

**문제**: 데이터 접근 로직과 비즈니스 로직의 혼합 방지

**구현**:
```python
class MemoryStore:
    def __init__(self, db_path, default_trust, hrr_dim):
        self._conn = sqlite3.connect(...)
        self._lock = threading.RLock()
        self._init_db()
    
    def add_fact(self, content, category, tags) -> int: ...
    def search_facts(self, query, ...) -> list[dict]: ...
    def update_fact(self, fact_id, ...) -> bool: ...
```

모든 SQL은 `_SCHEMA` + `MemoryStore` 메서드 내에 캡슐화. 외부엔 도메인 API만 노출.

### 패턴 ② Strategy Pattern (retrieval.py)

**문제**: 검색 전략(키워드/시맨틱/대수적)의 독립적 진화와 조합

**구현**:
```python
class FactRetriever:
    def __init__(self, store, fts_weight=0.4, jaccard_weight=0.3, hrr_weight=0.3):
        if not hrr._HAS_NUMPY:
            fts_weight, jaccard_weight, hrr_weight = 0.6, 0.4, 0.0
    
    def search(self, query, ...):
        relevance = (fts_w * fts + jaccard_w * jaccard + hrr_w * hrr_sim)
        score = relevance * trust_score
```

numpy 불가 시 자동으로 FTS5/Jaccard 비율로 재분배. 전략 교체가 클라이언트에 영향 없음.

### 패턴 ③ Adapter Pattern (__init__.py)

**문제**: 내부 도메인 모델(fact/entity) ↔ 외부 인터페이스(MemoryProvider/tool call) 변환

**구현**: `HolographicMemoryProvider`가 MemoryProvider ABC를 구현하면서 `MemoryStore` + `FactRetriever`를 조합. 툴 호출 → 내부 메서드 → JSON 직렬화의 번역 레이어.

---

## 2. retaindb — 데이터 안전성

### 패턴 ④ Write-Behind Queue (_WriteQueue)

**문제**: 네트워크 API 장애 시 데이터 유실 방지 + 비동기 쓰기로 응답성 확보

**구현**:
```python
class _WriteQueue:
    def __init__(self, client, db_path):
        self._q = queue.Queue()
        self._thread = threading.Thread(target=self._loop, daemon=True)
        self._init_db()           # pending 테이블 생성
        self._thread.start()
        # 크래시 복구: 이전 pending 행 재생
        for row in self._pending_rows():
            self._q.put((row_id, user_id, session_id, messages))
    
    def enqueue(self, user_id, session_id, messages):
        conn.execute("INSERT INTO pending ...")  # 먼저 영속화
        self._q.put((row_id, ...))               # 메모리 큐에 푸시
    
    def _loop(self):
        while True:
            item = self._q.get(timeout=5)
            if item is _ASYNC_SHUTDOWN: break
            self._flush_row(*item)
    
    def _flush_row(self, row_id, ...):
        try:
            self._client.ingest_session(...)
            conn.execute("DELETE FROM pending WHERE id = ?", (row_id,))
        except:
            conn.execute("UPDATE pending SET last_error = ?", (str(exc), row_id))
            time.sleep(2)  # 재시도 대기
```

핵심: **SQLite에 먼저 쓰고, 메모리 큐에 푸시**. 크래시 후 pending 행 자동 재생.

### 패턴 ⑤ Overlay Builder (_build_overlay)

**문제**: 다중 소스(profile + query + local)의 중복 제거와 토큰 예산 관리

**구현**:
```python
def _build_overlay(profile, query_result, local_entries=None):
    seen = [_norm(e) for e in (local_entries or [])]
    for m in profile.get("memories", [])[:5]:
        if _norm(content) not in seen:
            profile_items.append(content)
    for r in query_result.get("results", [])[:5]:
        if _norm(content) not in seen:
            query_items.append(content)
```

정규화 기반 seen-set으로 중복 제거. 각 항목 320자 제한으로 토큰 예산 보호.

---

## 3. hindsight — 복원력

### 패턴 ⑥ atexit Drain Hook

**문제**: 프로세스 종료 시 비동기 쓰기가 인터프리터 teardown과 경쟁

**구현**:
```python
def _register_atexit(self):
    if self._atexit_registered: return
    self._atexit_registered = True
    atexit.register(self._atexit_shutdown)

def _atexit_shutdown(self):
    if self._shutting_down.is_set(): return
    self.shutdown()

def shutdown(self):
    self._shutting_down.set()
    self._retain_queue.put(_WRITER_SENTINEL)
    self._writer_thread.join(timeout=10)
```

### 패턴 ⑦ Single-Writer Drain (writer_loop)

**문제**: ad-hoc 스레드가 인터프리터 shutdown과 경쟁하여 누수/경쟁 상태 발생

**구현**:
```python
def _ensure_writer(self):
    if self._writer_thread and self._writer_thread.is_alive(): return
    self._shutting_down.clear()
    self._writer_thread = threading.Thread(target=self._writer_loop, daemon=True)
    self._writer_thread.start()

def _writer_loop(self):
    while True:
        try:
            job = self._retain_queue.get(timeout=1.0)
        except queue.Empty:
            if self._shutting_down.is_set(): return
            continue
        try:
            if job is _WRITER_SENTINEL: return
            try: job()
            except Exception as exc: logger.warning(...)
        finally:
            self._retain_queue.task_done()
```

`task_done()` 보장 → `queue.join()` 동작. 단일 writer로 경쟁 제거.

### 패턴 ⑧ Embedded Retry with Client Recreation

**문제**: 로컬 임베디드 데몬이 idle timeout 후 종료되어 연결 오류 발생

**구현**:
```python
def _run_hindsight_operation(self, operation):
    client = self._get_client()
    try:
        return self._run_sync(operation(client))
    except Exception as exc:
        if not self._is_retriable_embedded_connection_error(exc):
            raise
        self._client = None
        client = self._get_client()
        return self._run_sync(operation(client))
```

특정 연결 오류만 재시도 + 클라이언트 재생성.

---

## 4. honcho — Context 최적화

### 패턴 ⑨ Cadence Gate (주기 제어)

**문제**: 매 턴마다 원격 API를 호출하면 비용/지연 누적

**구현**:
```python
if (self._turn_count - self._last_dialectic_turn) < self._effective_cadence():
    return  # 스킵

def _effective_cadence(self):
    if self._dialectic_empty_streak <= 0:
        return self._dialectic_cadence
    widened = self._dialectic_cadence + self._dialectic_empty_streak
    ceiling = self._dialectic_cadence * self._BACKOFF_MAX
    return min(widened, ceiling)
```

빈 응답 연속 시 effective_cadence가 backoff로 점진 증가 (최대 `_BACKOFF_MAX` 배).

### 패턴 ⑩ Multi-Pass Dialectic with Early Bail-out

**문제**: 단일 LLM 호출로 충분한 컨텍스트를 얻지 못할 수 있음

**구현**:
```python
def _run_dialectic_depth(self, query):
    results = []
    for i in range(self._dialectic_depth):  # 1~3
        if i > 0 and self._signal_sufficient(results[-1]):
            break  # early bail-out
        prompt = self._build_dialectic_prompt(i, results, is_cold)
        level = self._resolve_pass_level(i, query)
        result = self._manager.dialectic_query(self._session_key, prompt, level)
        results.append(result)
    return last_non_empty(results)

_PROPORTIONAL_LEVELS = {
    (1, 0): "base",
    (2, 0): "minimal", (2, 1): "base",
    (3, 0): "minimal", (3, 1): "base", (3, 2): "low",
}
```

패스별 reasoning_level을 비용 계층화. 충분하면 탈출.

### 패턴 ⑪ Stale Thread/Result Guard

**문제**: 행(hung) API 응답이 이후 프리페치를 영구 차단

**구현**:
```python
def _thread_is_live(self):
    age = time.monotonic() - self._prefetch_thread_started_at
    if age > timeout * self._STALE_THREAD_MULTIPLIER:
        return False  # dead 처리
    return True

# prefetch() 내부
stale_limit = self._dialectic_cadence * self._STALE_RESULT_MULTIPLIER
if fired_at >= 0 and (turn_count - fired_at) > stale_limit:
    dialectic_result = ""  # 오래된 결과 폐기
```

### 패턴 ⑫ Reasoning Heuristic (쿼리 길이 기반 적응형 레벨)

**문제**: 짧은 쿼리에 높은 reasoning level은 비용 낭비

**구현**:
```python
def _apply_reasoning_heuristic(self, base, query):
    n = len(query)
    bump = 0 if n < 120 else (1 if n < 400 else 2)
    return self._LEVEL_ORDER[min(base_idx + bump, cap_idx)]
```

120자 이하 → depth 유지, 120~400 → +1, 400+ → +2.

---

## 5. 패턴 종합 매핑

| 패턴 | 출처 | 해결 문제 | hyuncello_kg 적용 |
|------|------|-----------|-------------------|
| Repository | holographic | 데이터 접근 캡슐화 | GraphStore Port |
| Strategy | holographic | 검색 전략 조합 | Query Pipeline Retrieve 필터 |
| Adapter | holographic | 내부↔외부 변환 | Driving Port 구현체 |
| Write-Behind Queue | retaindb | 크래시 데이터 손실 | Event Bus (SQLite pending_events) |
| Overlay Builder | retaindb | 다중 소스 중복 제거 | Format 필터 |
| atexit Drain | hindsight | 비정상 종료 보호 | atexit.register → drain |
| Single-Writer Loop | hindsight | 경쟁 상태 | Event Bus 백그라운드 writer |
| Embedded Retry | hindsight | 연결 끊김 복구 | GraphStore 재연결 |
| Cadence Gate | honcho | 무조건 매턴 주입 | injection_cadence |
| Multi-Pass Bail-out | honcho | 비용 대비 효율 | Retrieve 깊이 적응 |
| Stale Guard | honcho | 오래된 결과 오염 | prefetch 결과 유통기한 |
| Reasoning Heuristic | retaindb | 쿼리 복잡도 무시 | Refine 필터 depth 조절 |
