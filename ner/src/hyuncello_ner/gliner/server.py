"""GLiNER zero-shot NER — server entry point + HTTP handler + multiprocessing pool.

Server (gliner-server):
  gliner-server --port 9999            # HTTP daemon with multiprocess workers
  GET  /health                          # status + model info
  POST /predict                         # {"text": "...", "labels": [...], "threshold": 0.5}

Symmetric with kiwi-server: long-running HTTP daemon for production use.
"""

from __future__ import annotations

import json
import logging
import multiprocessing
import os
import queue
import signal
import sys
import threading
import time
import uuid
from http.server import HTTPServer, BaseHTTPRequestHandler
from typing import Any, Dict, List, Optional

from hyuncello_ner.gliner.config import GlinerConfig
from hyuncello_ner.idle_watcher import IdleWatcher
from hyuncello_ner.models import Entity

# ── Logging ──────────────────────────────────────────────────────────────────

def _setup_logging(log_dir: str) -> logging.Logger:
    os.makedirs(log_dir, exist_ok=True)
    logging.basicConfig(
        level=logging.INFO,
        format="%(asctime)s [%(levelname)s] %(message)s",
        datefmt="%Y-%m-%d %H:%M:%S",
        handlers=[
            logging.StreamHandler(sys.stdout),
            logging.FileHandler(os.path.join(log_dir, "gliner-server.log"), mode="a"),
        ],
    )
    return logging.getLogger("gliner_server")


# ── Worker process ───────────────────────────────────────────────────────────

def _worker_main(model_name: str, task_queue: multiprocessing.Queue, result_queue: multiprocessing.Queue) -> None:
    """Child process: loads model once, serves requests until poisoned."""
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


# ── Inference Pool ───────────────────────────────────────────────────────────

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
        log = logging.getLogger("gliner_server")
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

        self._reader = threading.Thread(target=self._read_results, daemon=True)
        self._reader.start()

    def _read_results(self) -> None:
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
            "engine": "gliner",
            "model": self._config.model_name,
            "workers_total": len(self._workers),
            "workers_alive": alive,
            "predict_count": self._predict_count,
            "uptime_s": round(time.monotonic() - self._started_at, 1),
            "error": self._model_error,
        }

    def shutdown(self) -> None:
        log = logging.getLogger("gliner_server")
        self._shutdown = True
        for _ in self._workers:
            try:
                self._task_queue.put(None)
            except Exception:
                pass
        for w in self._workers:
            w.join(timeout=5)
        log.info("Inference pool shut down — %d predictions served", self._predict_count)


# ── HTTP Handler ─────────────────────────────────────────────────────────────

_pool: Optional[InferencePool] = None
_watcher: Optional[IdleWatcher] = None


class _Handler(BaseHTTPRequestHandler):
    def _send_json(self, code: int, obj: dict) -> None:
        try:
            body = json.dumps(obj, ensure_ascii=False).encode("utf-8")
            self.send_response(code)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            self.wfile.flush()
        except Exception as e:
            logging.getLogger("gliner_server").warning("Failed to send response: %s", e)

    def do_GET(self) -> None:
        if _watcher:
            _watcher.touch()
        if self.path == "/health":
            self._send_json(200, _pool.health())
        else:
            self._send_json(404, {"error": "not found"})

    def do_POST(self) -> None:
        if _watcher:
            _watcher.touch()
        request_id = uuid.uuid4().hex[:12]

        if self.path != "/predict":
            self._send_json(404, {"error": "not found", "request_id": request_id})
            return

        content_length = int(self.headers.get("Content-Length", 0))
        try:
            raw = self.rfile.read(content_length)
            payload = json.loads(raw)
        except (json.JSONDecodeError, ValueError) as exc:
            self._send_json(400, {"error": f"invalid request: {exc}", "request_id": request_id})
            return

        text = payload.get("text", "")
        labels = payload.get("labels", _pool._config.default_labels)
        threshold = payload.get("threshold", _pool._config.default_threshold)

        if not text:
            self._send_json(400, {"error": "field 'text' is required", "request_id": request_id})
            return

        log = logging.getLogger("gliner_server")
        log.info("POST /predict  id=%s  text=%d chars  labels=%s  threshold=%.2f",
                 request_id, len(text), labels, threshold)

        result = _pool.predict(request_id, text, labels, threshold)

        if "error" in result:
            status = 504 if "timed out" in result["error"] else 500
            self._send_json(status, result)
        else:
            self._send_json(200, result)

    def log_message(self, _fmt, *_args) -> None:
        pass


class _Server(HTTPServer):
    allow_reuse_address = True
    timeout = 1.0


# ── Main ─────────────────────────────────────────────────────────────────────

def main() -> None:
    """Entry point: gliner-server"""
    global _pool, _watcher

    multiprocessing.set_start_method("spawn", force=True)

    config = GlinerConfig()
    log = _setup_logging(config.log_dir)

    log.info("GLiNER server starting — model=%s port=%d workers=%d timeout=%ds",
             config.model_name, config.port, config.max_concurrent, config.request_timeout_s)

    _pool = InferencePool(config)
    try:
        _pool.start()
    except RuntimeError as e:
        log.critical("Cannot start server: %s", e)
        sys.exit(1)

    server = _Server((config.host, config.port), _Handler)
    log.info("Listening on %s:%d", config.host, config.port)

    # Idle watcher — auto-shutdown after N seconds of no requests
    _watcher = IdleWatcher()
    _watcher.start()
    log.info("Idle watcher started — timeout=%ds", _watcher.timeout_s)

    shutdown_event = threading.Event()

    def _handle_signal(signum, _frame):
        log.info("Signal %s received — shutting down…", signum)
        shutdown_event.set()

    signal.signal(signal.SIGTERM, _handle_signal)
    signal.signal(signal.SIGINT, _handle_signal)

    try:
        while not shutdown_event.is_set():
            server.handle_request()
    except KeyboardInterrupt:
        pass
    finally:
        log.info("Draining…")
        _pool.shutdown()
        server.server_close()
        log.info("Server stopped")


if __name__ == "__main__":
    main()
