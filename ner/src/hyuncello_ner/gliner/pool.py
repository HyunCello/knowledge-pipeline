"""InferencePool — multiprocessing workers for GIL-free GLiNER inference.

Each worker process loads the model independently, so CPU inference runs
truly in parallel across workers. Requests/results are routed via
multiprocessing.Queue.
"""

from __future__ import annotations

import logging
import multiprocessing
import queue
import threading
import time
from typing import Any, Dict, List, Optional

from hyuncello_ner.gliner.config import GlinerConfig
from hyuncello_ner.models import Entity, PredictResult

log = logging.getLogger("gliner_server")


def _worker_main(model_name: str, task_queue: multiprocessing.Queue, result_queue: multiprocessing.Queue) -> None:
    """Child process: loads model once, serves inference requests until poisoned."""
    from gliner import GLiNER

    try:
        model = GLiNER.from_pretrained(model_name)
        result_queue.put({"status": "ready"})
    except Exception as e:
        result_queue.put({"status": "error", "error": str(e)})
        return

    while True:
        try:
            task = task_queue.get(timeout=1.0)
        except queue.Empty:
            continue

        if task is None:  # shutdown signal
            break

        req_id = task["id"]
        text = task["text"]
        labels = task["labels"]
        threshold = task["threshold"]

        t0 = time.monotonic()
        try:
            raw = model.predict_entities(text, labels, flat_ner=True, threshold=threshold)
            entities = [
                Entity(
                    text=e.get("text", ""),
                    label=e.get("label", ""),
                    score=e.get("score", 0.0),
                    start=e.get("start", -1),
                    end=e.get("end", -1),
                )
                for e in raw
            ]
            elapsed = (time.monotonic() - t0) * 1000
            result_queue.put({
                "id": req_id,
                "entities": [e.to_dict() for e in entities],
                "elapsed_ms": round(elapsed, 1),
            })
        except Exception as e:
            elapsed = (time.monotonic() - t0) * 1000
            result_queue.put({
                "id": req_id,
                "entities": [],
                "elapsed_ms": round(elapsed, 1),
                "error": str(e),
            })


class InferencePool:
    """Manages child inference processes and routes requests/results."""

    def __init__(self, config: GlinerConfig):
        self._config = config
        self._task_queue = multiprocessing.Queue()
        self._result_queue = multiprocessing.Queue()
        self._workers: list[multiprocessing.Process] = []
        self._pending: Dict[str, Dict] = {}
        self._lock = threading.Lock()
        self._started_at = time.monotonic()
        self._predict_count = 0
        self._model_ready = False
        self._model_error: Optional[str] = None
        self._reader: Optional[threading.Thread] = None
        self._shutdown = False

    @property
    def is_ready(self) -> bool:
        return self._model_ready

    def start(self) -> None:
        """Fork worker processes. Raises on model load failure."""
        log.info("Starting %d inference worker(s) — model=%s", self._config.max_concurrent, self._config.model_name)

        for i in range(self._config.max_concurrent):
            p = multiprocessing.Process(
                target=_worker_main,
                args=(self._config.model_name, self._task_queue, self._result_queue),
                name=f"gliner-worker-{i}",
                daemon=True,
            )
            p.start()
            self._workers.append(p)

        # Block until first worker confirms model loaded (up to 60s)
        try:
            msg = self._result_queue.get(timeout=60)
            if msg.get("status") == "ready":
                self._model_ready = True
                log.info("Model loaded in worker process")
            else:
                self._model_error = msg.get("error", "unknown")
                raise RuntimeError(f"Model load failed: {self._model_error}")
        except queue.Empty:
            raise RuntimeError("Model load timed out (60s)")

        # Start result reader thread
        self._reader = threading.Thread(target=self._read_results, daemon=True)
        self._reader.start()

    def _read_results(self) -> None:
        """Background thread: reads results from workers, unblocks waiting requests."""
        while not self._shutdown:
            try:
                result = self._result_queue.get(timeout=0.5)
            except queue.Empty:
                continue

            req_id = result.get("id")
            with self._lock:
                pending = self._pending.pop(req_id, None)

            if pending is not None:
                pending["result"] = result
                pending["event"].set()

            if "entities" in result:
                self._predict_count += 1

    def predict(self, request_id: str, text: str, labels: List[str], threshold: float) -> Dict[str, Any]:
        """Submit inference request, block until result or timeout."""
        event = threading.Event()
        entry = {"event": event, "result": None}

        with self._lock:
            self._pending[request_id] = entry

        self._task_queue.put({
            "id": request_id,
            "text": text,
            "labels": labels,
            "threshold": threshold,
        })

        if event.wait(timeout=self._config.request_timeout_s):
            return entry["result"]
        else:
            with self._lock:
                self._pending.pop(request_id, None)
            return {
                "id": request_id,
                "entities": [],
                "elapsed_ms": 0,
                "error": f"inference timed out after {self._config.request_timeout_s}s",
            }

    def health(self) -> Dict[str, Any]:
        alive = sum(1 for w in self._workers if w.is_alive())
        return {
            "status": "ok" if self._model_ready else ("error" if self._model_error else "starting"),
            "model": self._config.model_name,
            "workers_total": len(self._workers),
            "workers_alive": alive,
            "predict_count": self._predict_count,
            "uptime_s": round(time.monotonic() - self._started_at, 1),
            "error": self._model_error,
        }

    def shutdown(self) -> None:
        """Signal workers to stop and wait for them."""
        self._shutdown = True
        for _ in self._workers:
            try:
                self._task_queue.put(None)  # poison pill
            except Exception:
                pass
        for w in self._workers:
            w.join(timeout=5)
        log.info("Inference pool shut down — %d predictions served", self._predict_count)
