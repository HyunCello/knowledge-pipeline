"""MeCab morpheme analyzer — symmetric CLI + Server architecture.

Wraps the system `mecab` binary via subprocess — same face as Kiwi / GLiNER.

CLI (mecab-cli):
  mecab-cli "한국어 문장"              # one-shot
  mecab-cli -f json "문장"            # JSON output
  echo "문장" | mecab-cli             # pipe

Server (mecab-server):
  mecab-server --port 9997            # HTTP daemon
  GET  /health                        # status check
  POST /tokenize                      # {"text": "..."} → {"tokens": [...]}

MeCab is the tier-3 fallback in the 3-tier NER pipeline:
  GLiNER (zero-shot) → Kiwi (morpheme) → MeCab (POS fallback)
"""

from __future__ import annotations

import argparse
import json
import signal
import subprocess
import sys
import threading
import time
from http.server import HTTPServer, BaseHTTPRequestHandler
from typing import List, Optional

from hyuncello_ner.idle_watcher import IdleWatcher
from hyuncello_ner.models import Token, TokenResult


# ── Engine ───────────────────────────────────────────────────────────────────

class MeCabEngine:
    """Subprocess-based MeCab analyzer. Requires `mecab` on PATH."""

    def __init__(self, mecab_bin: str = "mecab"):
        self._bin = mecab_bin
        self._available: Optional[bool] = None

    @property
    def is_available(self) -> bool:
        if self._available is None:
            self._available = self._check_binary()
        return self._available

    def _check_binary(self) -> bool:
        try:
            result = subprocess.run(
                [self._bin, "--version"],
                capture_output=True, text=True, timeout=5,
            )
            return result.returncode == 0
        except (FileNotFoundError, subprocess.TimeoutExpired):
            return False

    def tokenize(self, text: str) -> List[Token]:
        """Run mecab on input text, parse output into Token list."""
        if not self.is_available:
            raise RuntimeError(f"mecab binary not found: {self._bin}")

        result = subprocess.run(
            [self._bin],
            input=text,
            capture_output=True,
            text=True,
            timeout=10,
        )
        if result.returncode != 0:
            raise RuntimeError(f"mecab failed: {result.stderr.strip()}")

        tokens: List[Token] = []
        pos = 0
        for line in result.stdout.strip().split("\n"):
            if line == "EOS":
                break
            # MeCab output: surface\tfeature (pos,pos1,pos2,pos3,conj1,conj2,base,read,pron)
            parts = line.split("\t")
            if len(parts) < 2:
                continue

            surface = parts[0]
            feature = parts[1]
            tag = feature.split(",")[0]  # primary POS tag

            # Find actual position in original text
            start = text.find(surface, pos)
            if start == -1:
                start = pos
            pos = start + len(surface)

            tokens.append(Token(form=surface, tag=tag, start=start, length=len(surface)))

        return tokens

    def health(self) -> dict:
        return {
            "status": "ok" if self.is_available else "unavailable",
            "engine": "mecab",
            "binary": self._bin,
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
    """Entry point: mecab-cli"""
    parser = argparse.ArgumentParser(prog="mecab-cli", description="MeCab Korean Morpheme Analyzer CLI")
    parser.add_argument("text", nargs="?", help="Text to tokenize (reads from stdin if omitted)")
    parser.add_argument("--format", "-f", choices=["text", "json", "tsv"], default="text",
                        help="Output format")
    parser.add_argument("--mecab-bin", default="mecab",
                        help="Path to mecab binary (default: system mecab)")
    args = parser.parse_args()

    engine = MeCabEngine(mecab_bin=args.mecab_bin)

    if not engine.is_available:
        sys.stderr.write("[mecab-cli] Error: mecab binary not found on PATH\n")
        sys.exit(1)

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

_engine: Optional[MeCabEngine] = None
_watcher: Optional[IdleWatcher] = None


class _Handler(BaseHTTPRequestHandler):
    """HTTP handler for MeCab tokenize endpoint."""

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
            sys.stderr.write(f"[mecab-server] send error: {e}\n")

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

            if fmt == "text":
                self._send_json(200, {
                    "text": _format_text(tokens),
                    "elapsed_ms": round(elapsed, 1),
                })
                return

            result = TokenResult(request_id="0", tokens=tokens, elapsed_ms=elapsed)
            self._send_json(200, result.to_dict())
        except Exception as e:
            elapsed = (time.monotonic() - t0) * 1000
            self._send_json(500, {"error": str(e), "elapsed_ms": round(elapsed, 1)})

    def log_message(self, _fmt, *_args) -> None:
        pass


class _Server(HTTPServer):
    allow_reuse_address = True
    timeout = 1.0


def server_main() -> None:
    """Entry point: mecab-server"""
    global _engine, _watcher

    parser = argparse.ArgumentParser(prog="mecab-server", description="MeCab Morpheme HTTP Server")
    parser.add_argument("--host", default="0.0.0.0", help="Bind address (default: 0.0.0.0)")
    parser.add_argument("--port", type=int, default=9997, help="Port (default: 9997)")
    parser.add_argument("--mecab-bin", default="mecab", help="Path to mecab binary")
    args = parser.parse_args()

    _engine = MeCabEngine(mecab_bin=args.mecab_bin)

    if not _engine.is_available:
        sys.stderr.write(f"[mecab-server] Error: mecab binary not found: {args.mecab_bin}\n")
        sys.exit(1)

    sys.stderr.write(f"[mecab-server] Listening on {args.host}:{args.port}\n")
    sys.stderr.flush()

    server = _Server((args.host, args.port), _Handler)

    # Idle watcher — auto-shutdown after N seconds of no requests
    _watcher = IdleWatcher()
    _watcher.start()
    sys.stderr.write(f"[mecab-server] Idle watcher started — timeout={_watcher.timeout_s}s\n")
    sys.stderr.flush()

    shutdown_event = threading.Event()

    def _handle_signal(signum, _frame):
        sys.stderr.write(f"[mecab-server] Signal {signum} — shutting down\n")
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
        sys.stderr.write("[mecab-server] Stopped\n")
        sys.stderr.flush()


if __name__ == "__main__":
    cli_main()
