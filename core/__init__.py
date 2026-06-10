"""KG²RAG — Knowledge Graph + RAG Pipeline Engine."""
import logging

logger = logging.getLogger("hyuncello_kg.core")
logger.setLevel(logging.INFO)

if not logger.handlers:
    handler = logging.StreamHandler()
    handler.setFormatter(logging.Formatter("[%(name)s] %(message)s"))
    logger.addHandler(handler)
