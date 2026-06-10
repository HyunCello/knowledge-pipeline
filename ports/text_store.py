from typing import Protocol, runtime_checkable


@runtime_checkable
class TextStore(Protocol):
    """Driven Port: 텍스트 검색 저장소 추상화 (FTS5, BM25 등)"""

    def build_index(self, documents: list[dict]) -> None: ...

    def search(self, query: str, top_k: int) -> list[dict]: ...

    def drop_index(self) -> None: ...
