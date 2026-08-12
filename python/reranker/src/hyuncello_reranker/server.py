"""Cross-encoder reranker server — bge-reranker-v2-m3.

HTTP server that loads BAAI/bge-reranker-v2-m3 and provides a /rerank endpoint
for query-document relevance scoring.

Symmetric with gliner-server / kiwi-server: long-running HTTP daemon for
production use, managed by launchd.

Usage:
  reranker-server --port 9997            # HTTP daemon
  curl localhost:9997/rerank -d '{"query":"...", "documents":["...", "..."]}'

Environment:
  RERANKER_MODEL   model name (default: BAAI/bge-reranker-v2-m3)
  RERANKER_PORT    port (default: 9997)
  RERANKER_HOST    host (default: 0.0.0.0)
  RERANKER_IDLE_TIMEOUT  idle timeout in seconds (default: 600)
"""
from __future__ import annotations

import argparse
import json
import logging
import os
import signal
import sys
import time
import uuid
from http.server import HTTPServer, BaseHTTPRequestHandler
from typing import Optional

# Lazy imports — only needed when model loads
_model = None
_tokenizer = None
_model_name = None
_model_ready = False
_model_error = None
_predict_count = 0
_started_at = time.monotonic()


def _env(key: str, default: str) -> str:
    return os.environ.get(key, default)


def _env_int(key: str, default: int) -> int:
    return int(os.environ.get(key, str(default)))


def _env_float(key: str, default: float) -> float:
    return float(os.environ.get(key, str(default)))


class RerankerConfig:
    def __init__(self):
        self.model_name: str = _env("RERANKER_MODEL", "BAAI/bge-reranker-v2-m3")
        self.port: int = _env_int("RERANKER_PORT", 9997)
        self.host: str = _env("RERANKER_HOST", "0.0.0.0")
        self.idle_timeout: int = _env_int("RERANKER_IDLE_TIMEOUT", 600)
        self.max_length: int = _env_int("RERANKER_MAX_LENGTH", 512)
        self.batch_size: int = _env_int("RERANKER_BATCH_SIZE", 8)
        self.log_dir: str = os.path.expanduser("~/.hermes/logs")


def _setup_logging(config: RerankerConfig) -> logging.Logger:
    os.makedirs(config.log_dir, exist_ok=True)
    logging.basicConfig(
        level=logging.INFO,
        format="%(asctime)s [reranker] %(levelname)s %(message)s",
        handlers=[
            logging.StreamHandler(sys.stderr),
            logging.FileHandler(os.path.join(config.log_dir, "reranker-server.log"), mode="a"),
        ],
    )
    return logging.getLogger("reranker_server")


def _load_model(config: RerankerConfig, log: logging.Logger) -> None:
    """Load the bge-reranker-v2-m3 model. Called once at startup."""
    global _model, _tokenizer, _model_name, _model_ready, _model_error

    try:
        log.info("Loading model %s ...", config.model_name)
        import torch
        from transformers import AutoModelForSequenceClassification, AutoTokenizer

        _tokenizer = AutoTokenizer.from_pretrained(config.model_name)
        _model = AutoModelForSequenceClassification.from_pretrained(
            config.model_name,
            torch_dtype=torch.float32,  # CPU only — FP32 for stability
        )
        _model.eval()
        _model_name = config.model_name
        _model_ready = True
        log.info("Model loaded: %s (params=%s)", config.model_name,
                 sum(p.numel() for p in _model.parameters()) / 1e6)
    except Exception as e:
        _model_error = str(e)
        log.error("Failed to load model: %s", e)
        raise


def _score_pairs(query: str, documents: list[str], config: RerankerConfig,
                 log: logging.Logger) -> list[float]:
    """Score query-document pairs using the cross-encoder model."""
    global _predict_count

    if not _model_ready:
        raise RuntimeError("Model not ready")

    import torch

    scores = []
    # Process in batches to avoid OOM on large candidate lists
    for i in range(0, len(documents), config.batch_size):
        batch_docs = documents[i:i + config.batch_size]
        pairs = [[query, doc] for doc in batch_docs]

        with torch.no_grad():
            inputs = _tokenizer(
                pairs,
                padding=True,
                truncation=True,
                max_length=config.max_length,
                return_tensors="pt",
            )
            logits = _model(**inputs).logits.squeeze(-1)
            batch_scores = logits.tolist()
            scores.extend(batch_scores)

    _predict_count += 1
    return scores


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
            logging.getLogger("reranker_server").warning("Failed to send response: %s", e)

    def do_GET(self) -> None:
        if self.path == "/health":
            self._send_json(200, {
                "status": "ok" if _model_ready else ("error" if _model_error else "starting"),
                "engine": "bge-reranker",
                "model": _model_name,
                "predict_count": _predict_count,
                "uptime_s": round(time.monotonic() - _started_at, 1),
                "error": _model_error,
            })
        else:
            self._send_json(404, {"error": "not found"})

    def do_POST(self) -> None:
        request_id = uuid.uuid4().hex[:12]

        if self.path != "/rerank":
            self._send_json(404, {"error": "not found", "request_id": request_id})
            return

        if not _model_ready:
            self._send_json(503, {"error": "model not ready", "request_id": request_id})
            return

        content_length = int(self.headers.get("Content-Length", 0))
        try:
            raw = self.rfile.read(content_length)
            payload = json.loads(raw)
        except (json.JSONDecodeError, ValueError) as exc:
            self._send_json(400, {"error": f"invalid request: {exc}", "request_id": request_id})
            return

        query = payload.get("query", "")
        documents = payload.get("documents", [])

        if not query or not documents:
            self._send_json(400, {"error": "fields 'query' and 'documents' are required",
                                  "request_id": request_id})
            return

        log = logging.getLogger("reranker_server")
        log.info("POST /rerank  id=%s  query=%d chars  docs=%d", request_id, len(query), len(documents))

        try:
            config = _Handler._config
            scores = _score_pairs(query, documents, config, log)

            # Sort by score descending, return indices
            indexed = list(enumerate(scores))
            indexed.sort(key=lambda x: x[1], reverse=True)
            ranked_indices = [i for i, _ in indexed]
            ranked_scores = [s for _, s in indexed]

            self._send_json(200, {
                "scores": scores,
                "ranked_indices": ranked_indices,
                "ranked_scores": ranked_scores,
                "request_id": request_id,
            })
        except Exception as e:
            log.error("Rerank failed: %s", e)
            self._send_json(500, {"error": str(e), "request_id": request_id})

    def log_message(self, format, *args):
        pass  # suppress default access log

    _config: RerankerConfig = None


class _Server(HTTPServer):
    """HTTP server with idle timeout watcher."""

    def __init__(self, addr, handler, idle_timeout: int):
        super().__init__(addr, handler)
        self._idle_timeout = idle_timeout
        self._last_request = time.monotonic()
        self._shutdown = False

    def handle_request(self):
        super().handle_request()
        self._last_request = time.monotonic()

    def should_shutdown(self) -> bool:
        if self._idle_timeout <= 0:
            return False
        return (time.monotonic() - self._last_request) > self._idle_timeout


def main() -> None:
    """Entry point: reranker-server"""
    parser = argparse.ArgumentParser(prog="reranker-server",
                                     description="bge-reranker-v2-m3 Cross-Encoder HTTP Server")
    parser.add_argument("--port", type=int, default=None, help="Port (default: 9997)")
    parser.add_argument("--host", type=str, default=None, help="Host (default: 0.0.0.0)")
    args = parser.parse_args()

    config = RerankerConfig()
    if args.port:
        config.port = args.port
    if args.host:
        config.host = args.host

    log = _setup_logging(config)
    _Handler._config = config

    # Load model at startup
    _load_model(config, log)

    # Signal handlers
    def _signal(signum, frame):
        log.info("Signal %d — shutting down", signum)
        sys.exit(0)

    signal.signal(signal.SIGTERM, _signal)
    signal.signal(signal.SIGINT, _signal)

    server = _Server((config.host, config.port), _Handler, config.idle_timeout)
    sys.stderr.write(f"[reranker-server] Listening on {config.host}:{config.port}\n")
    log.info("Server listening on %s:%d (idle_timeout=%ds)", config.host, config.port, config.idle_timeout)

    try:
        while True:
            server.handle_request()
            if server.should_shutdown():
                log.info("Idle timeout (%ds) — shutting down", config.idle_timeout)
                break
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()
        log.info("Server stopped — %d predictions served", _predict_count)
        sys.stderr.write("[reranker-server] Stopped\n")
