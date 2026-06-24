"""hyuncello_kg — Knowledge Graph + RAG Pipeline + Hermes MemoryProvider

3-layer architecture:
  hermes/  — Hermes Agent integration (provider, alembic, prefetch, event_bus)
  core/    — KG²RAG engine (query, index, ingest, refine, sync, common)
  ports/   — Interface contracts (GraphStore, VectorStore, TextStore)
"""
from .hermes import HyuncelloKGMemoryProvider


def register(ctx):
    """Hermes plugin registration entrypoint."""
    ctx.register_memory_provider(HyuncelloKGMemoryProvider())


__all__ = ["HyuncelloKGMemoryProvider", "register"]
