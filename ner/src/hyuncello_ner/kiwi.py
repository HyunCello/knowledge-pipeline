"""Kiwi morpheme analyzer — symmetric CLI + Server architecture.

CLI (kiwi-cli):
  kiwi-cli "한국어 문장"              # one-shot
  kiwi-cli -f json "문장"            # JSON output
  echo "문장" | kiwi-cli             # pipe

Server (kiwi-server):
  kiwi-server --port 9998            # HTTP daemon
  GET  /health                       # status check
  POST /tokenize                     # {"text": "..."} → {"tokens": [...]}

Both share the same KiwiEngine — model loads once, stays warm.
"""

from __future__ import annotations

import argparse
import json
import signal
import sys
import threading
import time
from http.server import HTTPServer, BaseHTTPRequestHandler
from typing import Any, Dict, List, Optional

from hyuncello_ner.idle_watcher import IdleWatcher
from hyuncello_ner.models import Token, TokenResult


# ── Engine ───────────────────────────────────────────────────────────────────

class KiwiEngine:
    """Lazy-loading Kiwi morpheme analyzer."""

    def __init__(self):
        self._kiwi = None
        self._load_time_ms: float = 0

    @property
    def is_loaded(self) -> bool:
        return self._kiwi is not None

    @property
    def load_time_ms(self) -> float:
        return self._load_time_ms

    def ensure_loaded(self) -> None:
        if self._kiwi is not None:
            return
        from kiwipiepy import Kiwi as _Kiwi

        t0 = time.monotonic()
        self._kiwi = _Kiwi()
        self._load_time_ms = (time.monotonic() - t0) * 1000

    def tokenize(self, text: str) -> List[Token]:
        self.ensure_loaded()
        raw = self._kiwi.tokenize(text)
        return [Token(form=t.form, tag=t.tag, start=t.start, length=t.len) for t in raw]

    def health(self) -> dict:
        return {
            "status": "ok" if self.is_loaded else "not_loaded",
            "engine": "kiwi",
            "load_time_ms": round(self._load_time_ms, 1) if self._load_time_ms else None,
        }


# ── Formatters ───────────────────────────────────────────────────────────────

def _format_text(tokens: List[Token]) -> str:
    return " ".join(f"{t.form}/{t.tag}" for t in tokens)


def _format_tsv(tokens: List[Token]) -> str:
    lines = ["form\ttag\tstart\tlen"]
    for t in tokens:
        lines.append(f"{t.form}\t{t.tag}\t{t.start}\t{t.length}")
    return "\n".join(lines)


# ── CLI ──────────────────────────────────────────────────────────────────────

def cli_main() -> None:
    """Entry point: kiwi-cli"""
    parser = argparse.ArgumentParser(prog="kiwi-cli", description="Kiwi Korean Morpheme Analyzer")
    parser.add_argument("text", nargs="?", help="Text to tokenize (reads from stdin if omitted)")
    parser.add_argument("--format", "-f", choices=["text", "json", "tsv"], default="text",
                        help="Output format")
    args = parser.parse_args()

    engine = KiwiEngine()

    # Resolve input text
    if args.text:
        text = args.text
    elif not sys.stdin.isatty():
        text = sys.stdin.read().strip()
    else:
        parser.print_help()
        sys.exit(1)

    if not text:
        sys.exit(0)

    tokens = engine.tokenize(text)

    if args.format == "json":
        print(json.dumps([t.to_dict() for t in tokens], ensure_ascii=False))
    elif args.format == "tsv":
        print(_format_tsv(tokens))
    else:
        print(_format_text(tokens))


# ── Server ───────────────────────────────────────────────────────────────────

_engine: Optional[KiwiEngine] = None
_watcher: Optional[IdleWatcher] = None


class _Handler(BaseHTTPRequestHandler):
    """HTTP handler for Kiwi tokenize endpoint."""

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
            sys.stderr.write(f"[kiwi-server] send error: {e}\n")

    def do_GET(self) -> None:
        if _watcher:
            _watcher.touch()
        if self.path == "/health":
            self._send_json(200, _engine.health())
        else:
            self._send_json(404, {"error": "not found"})

    def do_POST(self) -> None:
        if _watcher:
            _watcher.touch()
        if self.path != "/tokenize":
            self._send_json(404, {"error": "not found"})
            return

        content_length = int(self.headers.get("Content-Length", 0))
        try:
            payload = json.loads(self.rfile.read(content_length))
        except (json.JSONDecodeError, ValueError) as e:
            self._send_json(400, {"error": f"invalid json: {e}"})
            return

        text = payload.get("text", "")
        fmt = payload.get("format", "json")

        if not text:
            self._send_json(400, {"error": "field 'text' is required"})
            return

        t0 = time.monotonic()
        try:
            tokens = _engine.tokenize(text)
            elapsed = (time.monotonic() - t0) * 1000

            if fmt == "json":
                result = TokenResult(request_id="0", tokens=tokens, elapsed_ms=elapsed)
            elif fmt == "text":
                result = TokenResult(request_id="0", tokens=tokens, elapsed_ms=elapsed)
                self._send_json(200, {
                    "text": _format_text(tokens),
                    "elapsed_ms": round(elapsed, 1),
                })
                return
            else:
                result = TokenResult(request_id="0", tokens=[], elapsed_ms=elapsed, error=f"unknown format: {fmt}")

            self._send_json(200, result.to_dict())
        except Exception as e:
            elapsed = (time.monotonic() - t0) * 1000
            self._send_json(500, {"error": str(e), "elapsed_ms": round(elapsed, 1)})

    def log_message(self, fmt, *args) -> None:
        pass  # suppress default stderr logging


class _Server(HTTPServer):
    allow_reuse_address = True
    timeout = 1.0


def server_main() -> None:
    """Entry point: kiwi-server"""
    global _engine, _watcher

    parser = argparse.ArgumentParser(prog="kiwi-server", description="Kiwi Morpheme HTTP Server")
    parser.add_argument("--host", default="0.0.0.0", help="Bind address (default: 0.0.0.0)")
    parser.add_argument("--port", type=int, default=9998, help="Port (default: 9998)")
    args = parser.parse_args()

    _engine = KiwiEngine()
    _engine.ensure_loaded()

    sys.stderr.write(f"[kiwi-server] Listening on {args.host}:{args.port}\n")
    sys.stderr.flush()

    server = _Server((args.host, args.port), _Handler)

    # Idle watcher — auto-shutdown after N seconds of no requests
    _watcher = IdleWatcher()
    _watcher.start()
    sys.stderr.write(f"[kiwi-server] Idle watcher started — timeout={_watcher.timeout_s}s\n")
    sys.stderr.flush()

    shutdown_event = threading.Event()

    def _handle_signal(signum, _frame):
        sys.stderr.write(f"[kiwi-server] Signal {signum} — shutting down\n")
        sys.stderr.flush()
        shutdown_event.set()

    signal.signal(signal.SIGTERM, _handle_signal)
    signal.signal(signal.SIGINT, _handle_signal)

    try:
        while not shutdown_event.is_set():
            server.handle_request()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()
        sys.stderr.write("[kiwi-server] Stopped\n")
        sys.stderr.flush()


if __name__ == "__main__":
    cli_main()
