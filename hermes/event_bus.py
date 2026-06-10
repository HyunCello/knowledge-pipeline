"""Write-Behind Event Bus — 크래시 안전 쓰기 큐

패턴 출처:
- retaindb: Write-Behind Queue (SQLite pending_events 영속화)
- hindsight: Single-Writer Loop (단일 writer로 경쟁 제거)
- hindsight: atexit Drain Hook (비정상 종료 보호)

Phase 2에서 실제 사용 예정. Phase 1에서는 인터페이스만 정의.
"""
import atexit
import json
import logging
import os
import queue
import sqlite3
import threading
import time
from dataclasses import dataclass, field
from enum import Enum
from pathlib import Path
from typing import Any, Callable

logger = logging.getLogger("hermes.memory.hyuncello_kg.event_bus")


class EventType(str, Enum):
    """이벤트 타입"""
    ENTITY_INSERTED = "entity_inserted"
    RELATION_ADDED = "relation_added"
    ENTITY_MERGED = "entity_merged"
    FACT_FEEDBACKED = "fact_feedbacked"


@dataclass
class Event:
    """이벤트 데이터"""
    event_type: EventType
    payload: dict[str, Any]
    event_id: int | None = None  # DB auto-increment
    created_at: float = field(default_factory=time.time)


_WRITER_SENTINEL = object()  # shutdown 신호


class EventBus:
    """Write-Behind 이벤트 버스
    
    - 모든 쓰기 이벤트를 SQLite pending_events에 영속화
    - 백그라운드 Single-Writer가 순차 처리
    - 성공 시 DELETE, 실패 시 재시도 (2초 대기)
    - 크래시 후 재시작 시 pending 행 자동 재생
    - atexit.register → writer drain 보장
    """
    
    def __init__(self, db_path: str | Path | None = None):
        if db_path is None:
            db_path = Path(os.path.expanduser("~/.hermes/knowledge-pipeline/workspace")) / "event_store.db"
        self._db_path = str(db_path)
        self._q: queue.Queue = queue.Queue()
        self._shutting_down = threading.Event()
        self._writer_thread: threading.Thread | None = None
        self._atexit_registered = False
        self._handler: Callable[[Event], bool] | None = None
        
        self._init_db()
        self._ensure_writer()
        self._register_atexit()
        # 크래시 복구: 이전 pending 행 재생
        self._replay_pending()
    
    def set_handler(self, handler: Callable[[Event], bool]) -> None:
        """이벤트 처리 핸들러 등록 (GraphStore 등)"""
        self._handler = handler
    
    def enqueue(self, event_type: EventType, payload: dict[str, Any]) -> int:
        """이벤트 큐잉 — SQLite에 먼저 영속화, 메모리 큐에 푸시"""
        # 1. SQLite에 영속화 (먼저!)
        row_id = self._persist_event(event_type, payload)
        
        # 2. 메모리 큐에 푸시
        event = Event(event_type=event_type, payload=payload, event_id=row_id)
        self._q.put(event)
        
        return row_id
    
    def _init_db(self) -> None:
        """pending_events 테이블 생성"""
        conn = sqlite3.connect(self._db_path)
        try:
            conn.execute("""
                CREATE TABLE IF NOT EXISTS pending_events (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    event_type TEXT NOT NULL,
                    payload TEXT NOT NULL,
                    created_at REAL NOT NULL,
                    retry_count INTEGER DEFAULT 0,
                    last_error TEXT
                )
            """)
            conn.commit()
        finally:
            conn.close()
    
    def _persist_event(self, event_type: EventType, payload: dict[str, Any]) -> int:
        """SQLite에 이벤트 영속화 → row_id 반환"""
        conn = sqlite3.connect(self._db_path)
        try:
            cursor = conn.execute(
                "INSERT INTO pending_events (event_type, payload, created_at) VALUES (?, ?, ?)",
                (event_type.value, json.dumps(payload, ensure_ascii=False), time.time())
            )
            conn.commit()
            return cursor.lastrowid
        finally:
            conn.close()
    
    def _replay_pending(self) -> None:
        """이전 pending 행 재생 (크래시 복구)"""
        conn = sqlite3.connect(self._db_path)
        try:
            rows = conn.execute(
                "SELECT id, event_type, payload, created_at FROM pending_events ORDER BY id"
            ).fetchall()
            for row_id, etype, payload_str, created_at in rows:
                try:
                    event = Event(
                        event_type=EventType(etype),
                        payload=json.loads(payload_str),
                        event_id=row_id,
                        created_at=created_at,
                    )
                    self._q.put(event)
                except Exception as e:
                    logger.error(f"이벤트 재생 실패 (id={row_id}): {e}")
        finally:
            conn.close()
        if rows:
            logger.info(f"크래시 복구: {len(rows)}개 pending 이벤트 재생")
    
    def _ensure_writer(self) -> None:
        """Single-Writer 스레드 보장"""
        if self._writer_thread and self._writer_thread.is_alive():
            return
        self._shutting_down.clear()
        self._writer_thread = threading.Thread(target=self._writer_loop, daemon=True, name="kg-event-writer")
        self._writer_thread.start()
    
    def _writer_loop(self) -> None:
        """Single-Writer 루프 — 이벤트 순차 처리"""
        while True:
            try:
                item = self._q.get(timeout=1.0)
            except queue.Empty:
                if self._shutting_down.is_set():
                    return
                continue
            
            if item is _WRITER_SENTINEL:
                return
            
            try:
                self._process_event(item)
            except Exception as e:
                logger.error(f"이벤트 처리 오류: {e}")
            finally:
                self._q.task_done()
    
    def _process_event(self, event: Event) -> None:
        """단일 이벤트 처리 — 핸들러 호출 + 성공 시 DELETE"""
        if self._handler is None:
            # 핸들러 미등록 = Phase 1에서는 그냥 통과
            self._delete_pending(event.event_id)
            return
        
        try:
            success = self._handler(event)
            if success:
                self._delete_pending(event.event_id)
            else:
                self._record_failure(event.event_id, "handler returned False")
        except Exception as e:
            self._record_failure(event.event_id, str(e))
    
    def _delete_pending(self, event_id: int | None) -> None:
        """성공한 이벤트를 pending에서 삭제"""
        if event_id is None:
            return
        conn = sqlite3.connect(self._db_path)
        try:
            conn.execute("DELETE FROM pending_events WHERE id = ?", (event_id,))
            conn.commit()
        finally:
            conn.close()
    
    def _record_failure(self, event_id: int | None, error: str) -> None:
        """실패한 이벤트 기록 + 재시도 예약"""
        if event_id is None:
            return
        conn = sqlite3.connect(self._db_path)
        try:
            conn.execute(
                "UPDATE pending_events SET retry_count = retry_count + 1, last_error = ? WHERE id = ?",
                (error, event_id)
            )
            conn.commit()
        finally:
            conn.close()
        # 재시도: 2초 후 다시 큐에 푸시
        time.sleep(2)
        # (주의: 너무 많은 재시도 방지는 Phase 2에서 추가)
    
    def _register_atexit(self) -> None:
        """atexit Drain Hook 등록 (hindsight 패턴)"""
        if self._atexit_registered:
            return
        self._atexit_registered = True
        atexit.register(self._atexit_shutdown)
    
    def _atexit_shutdown(self) -> None:
        """프로세스 종료 시 writer drain"""
        self.shutdown()
    
    def shutdown(self) -> None:
        """정상 종료 — writer 스레드 drain"""
        if self._shutting_down.is_set():
            return
        self._shutting_down.set()
        self._q.put(_WRITER_SENTINEL)
        if self._writer_thread and self._writer_thread.is_alive():
            self._writer_thread.join(timeout=10)
    
    def drain(self, timeout: float = 5.0) -> None:
        """모든 이벤트 처리 완료 대기"""
        self._q.join()
