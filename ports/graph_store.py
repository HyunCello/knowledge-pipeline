from typing import Protocol, runtime_checkable


@runtime_checkable
class GraphStore(Protocol):
    """Driven Port: 그래프 저장소 추상화 (GraphML, Neo4j 등)"""

    def get_graph(self): ...  # -> nx.Graph | None

    def insert_entity(
        self, name: str, entity_type: str, description: str, origin: str = "hermes"
    ) -> bool: ...

    def insert_relation(
        self,
        source: str,
        target: str,
        relation: str,
        description: str = "",
        origin: str = "hermes",
    ) -> bool: ...

    def factcheck(self, entity_name: str) -> dict | None: ...

    def save(self) -> bool: ...

    def invalidate(self) -> None: ...

    def find_node_by_entity_id(self, entity_name: str): ...  # -> node_id | None

    def search_graph_direct(
        self, query_entities: list[str], max_hops: int = 1, top_k: int = 10
    ) -> list[dict]: ...
