"""KG²RAG — Knowledge Graph + RAG Pipeline"""
import logging

logger = logging.getLogger("hyuncello_kg")
logger.setLevel(logging.INFO)

if not logger.handlers:
    handler = logging.StreamHandler()
    handler.setFormatter(logging.Formatter("[%(name)s] %(message)s"))
    logger.addHandler(handler)
