from typing import Protocol, runtime_checkable


@runtime_checkable
class VectorStore(Protocol):
    """Driven Port: 벡터 저장소 추상화 (FAISS, CloudVec 등)"""

    def upsert(self, id: str, embedding: list[float], metadata: dict) -> bool: ...

    def search(self, query_embedding: list[float], top_k: int) -> list[dict]: ...

    def delete(self, ids: list[str]) -> bool: ...
