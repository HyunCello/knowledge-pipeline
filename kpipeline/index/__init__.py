"""
KG²RAG — Index 모듈
LightRAG 인덱싱: 전체 Wiki, Split 장 파일, 책 분할
"""
from .full_index import run_full_index
from .split_index import run_split_index
from .split_books import run_split_books

__all__ = ["run_full_index", "run_split_index", "run_split_books"]
