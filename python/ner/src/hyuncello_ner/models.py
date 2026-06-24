"""Shared data models for NER pipeline."""

from __future__ import annotations

import json
from dataclasses import dataclass, field
from typing import Any, Dict, List, Optional


@dataclass
class Token:
    """A single morpheme token from morpheme analysis."""

    form: str
    tag: str
    start: int
    length: int

    def to_dict(self) -> Dict[str, Any]:
        return {"form": self.form, "tag": self.tag, "start": self.start, "len": self.length}


@dataclass
class Entity:
    """A named entity extracted by NER."""

    text: str
    label: str
    score: float
    start: int = -1
    end: int = -1

    def to_dict(self) -> Dict[str, Any]:
        return {
            "text": self.text,
            "label": self.label,
            "score": round(self.score, 4),
            "start": self.start,
            "end": self.end,
        }


@dataclass
class PredictResult:
    """Result from a prediction request."""

    request_id: str
    entities: List[Entity] = field(default_factory=list)
    elapsed_ms: float = 0.0
    error: Optional[str] = None

    def to_dict(self) -> Dict[str, Any]:
        obj: Dict[str, Any] = {
            "request_id": self.request_id,
            "entities": [e.to_dict() for e in self.entities],
            "elapsed_ms": round(self.elapsed_ms, 1),
        }
        if self.error:
            obj["error"] = self.error
        return obj

    def to_json(self) -> str:
        return json.dumps(self.to_dict(), ensure_ascii=False)


@dataclass
class TokenResult:
    """Result from a tokenization request."""

    request_id: str
    tokens: List[Token] = field(default_factory=list)
    elapsed_ms: float = 0.0
    error: Optional[str] = None

    def to_dict(self) -> Dict[str, Any]:
        obj: Dict[str, Any] = {
            "id": self.request_id,
            "tokens": [t.to_dict() for t in self.tokens],
            "elapsed_ms": round(self.elapsed_ms, 1),
        }
        if self.error:
            obj["error"] = self.error
        return obj

    def to_json(self) -> str:
        return json.dumps(self.to_dict(), ensure_ascii=False)
