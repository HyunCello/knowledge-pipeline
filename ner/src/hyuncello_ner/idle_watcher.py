"""Idle timeout watcher — kills the server after N seconds of no requests.

Usage (inside server main):
    from hyuncello_ner.idle_watcher import IdleWatcher

    watcher = IdleWatcher(timeout_s=600)  # 10 minutes
    watcher.start()

    # In each HTTP handler method:
    watcher.touch()

The watcher runs a daemon thread that checks every 30s.
When the idle timeout expires, it calls sys.exit(0) —
launchd (KeepAlive=false) will NOT restart it.

Override the timeout via environment variable:
    NER_IDLE_TIMEOUT=600  (seconds, 0 = disabled)
"""

from __future__ import annotations

import os
import sys
import threading
import time
from typing import Optional


class IdleWatcher:
    """Monitors time since last request; exits the process on timeout."""

    def __init__(self, timeout_s: Optional[int] = None):
        if timeout_s is None:
            timeout_s = int(os.environ.get("NER_IDLE_TIMEOUT", "600"))
        self._timeout = timeout_s
        self._last_activity = time.monotonic()
        self._lock = threading.Lock()
        self._stopped = False
        self._thread: Optional[threading.Thread] = None

    @property
    def timeout_s(self) -> int:
        return self._timeout

    @property
    def idle_seconds(self) -> float:
        with self._lock:
            return time.monotonic() - self._last_activity

    @property
    def is_running(self) -> bool:
        return self._thread is not None and self._thread.is_alive()

    def touch(self) -> None:
        """Record a request — resets the idle timer."""
        with self._lock:
            self._last_activity = time.monotonic()

    def start(self) -> None:
        """Start the background watcher thread."""
        if self._timeout <= 0:
            sys.stderr.write("[idle_watcher] Timeout disabled (NER_IDLE_TIMEOUT=0) — not starting\n")
            sys.stderr.flush()
            return

        if self._thread is not None and self._thread.is_alive():
            return  # already running

        self._thread = threading.Thread(target=self._loop, daemon=True, name="idle-watcher")
        self._thread.start()
        sys.stderr.write(f"[idle_watcher] Started — timeout={self._timeout}s check_interval=30s\n")
        sys.stderr.flush()

    def stop(self) -> None:
        """Stop the watcher without exiting the process."""
        self._stopped = True

    def _loop(self) -> None:
        check_interval = 30  # seconds between checks

        while not self._stopped:
            time.sleep(check_interval)

            if self._stopped:
                break

            idle = self.idle_seconds
            if idle >= self._timeout:
                sys.stderr.write(
                    f"[idle_watcher] Idle for {idle:.0f}s >= {self._timeout}s — shutting down\n"
                )
                sys.stderr.flush()
                # Use os._exit to avoid hanging in atexit handlers
                # (the server may have resources that take long to clean up)
                os._exit(0)
