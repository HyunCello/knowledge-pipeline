"""GLiNER server configuration — all settings from environment variables."""

from __future__ import annotations

import os


def _env(key: str, default: str) -> str:
    return os.environ.get(key, default)


def _env_int(key: str, default: int) -> int:
    return int(os.environ.get(key, str(default)))


class GlinerConfig:
    """Immutable server configuration sourced from environment."""

    def __init__(self):
        self.model_name: str = _env("GLINER_MODEL", "urchade/gliner_small")
        self.port: int = _env_int("GLINER_PORT", 9999)
        self.host: str = _env("GLINER_HOST", "0.0.0.0")
        self.request_timeout_s: int = _env_int("GLINER_REQUEST_TIMEOUT", 30)
        self.max_concurrent: int = _env_int("GLINER_MAX_CONCURRENT", 2)
        self.default_labels: list[str] = ["person", "organization", "tech", "concept"]
        self.default_threshold: float = 0.5
        self.log_dir: str = os.path.expanduser("~/.hermes/logs")

    def __repr__(self) -> str:
        return (
            f"GlinerConfig(model={self.model_name!r}, port={self.port}, "
            f"workers={self.max_concurrent}, timeout={self.request_timeout_s}s)"
        )
