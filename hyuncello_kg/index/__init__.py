"""
KG²RAG — Index 모듈
LightRAG 인덱싱: 전체 Wiki, Split 장 파일, 책 분할, Slack MD, Notion(뼈대), Linear(뼈대)
"""
from .full_index import run_full_index
from .split_index import run_split_index
from .split_books import run_split_books
from .slack_index import run_slack_index
from .notion_index import run_notion_index
from .linear_index import run_linear_index

__all__ = [
    "run_full_index",
    "run_split_index",
    "run_split_books",
    "run_slack_index",
    "run_notion_index",
    "run_linear_index",
]
