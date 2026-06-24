"""hyuncello_kg — Knowledge Graph + RAG Pipeline + Hermes MemoryProvider

Architecture:
  Go binary (cmd/hyuncello-kg) — KG²RAG engine (query, ingest, extract, MCP)
  hermes/  — Hermes Agent MemoryProvider (Python wrapper, subprocess calls)
  ner/     — Python NER servers (GLiNER + Kiwi, HTTP)
"""
from .hermes import HyuncelloKGMemoryProvider


def register(ctx):
    """Hermes plugin registration entrypoint."""
    ctx.register_memory_provider(HyuncelloKGMemoryProvider())


__all__ = ["HyuncelloKGMemoryProvider", "register"]
