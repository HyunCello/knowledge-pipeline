"""hyuncello_kg — Knowledge Graph + RAG Pipeline + Hermes MemoryProvider

Architecture:
  Go binary (cmd/hyuncello-kg) — KG²RAG engine (query, ingest, extract, MCP)
  python/hermes/ — Hermes Agent MemoryProvider (Python wrapper, subprocess calls)
  python/ner/    — Python NER servers (GLiNER + Kiwi, HTTP)
"""
from .python.hermes import HyuncelloKGMemoryProvider


def register(ctx):
    """Hermes plugin registration entrypoint."""
    ctx.register_memory_provider(HyuncelloKGMemoryProvider())


__all__ = ["HyuncelloKGMemoryProvider", "register"]
