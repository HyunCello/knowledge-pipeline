"""
삼중 쿼리 파이프라인 데이터 클래스 — KG²RAG
"""
from dataclasses import dataclass, field


@dataclass
class SearchResult:
    doc_id: str
    content: str
    score: float
    source: str  # "vector" | "kg" | "keyword"
    metadata: dict = field(default_factory=dict)  # 추가: degree, entity_type 등


@dataclass
class QueryResult:
    answer: str | None
    search_results: list[SearchResult] = field(default_factory=list)
    vector_count: int = 0
    kg_count: int = 0
    keyword_count: int = 0
    search_only: bool = False
