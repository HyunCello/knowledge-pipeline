"""
GraphML 로더 + degree 계산
"""
import os
import networkx as nx
from pathlib import Path
from . import logger


def load_graph(graphml_path: str | Path | None = None) -> nx.Graph:
    """
    GraphML 그래프 로드
    기본: knowledge-pipeline/workspace/graph_chunk_entity_relation_clean.graphml
    """
    if graphml_path is None:
        workspace = os.path.expanduser("~/.hermes/plugins/hyuncello_kg/workspace")
        graphml_path = os.path.join(workspace, "graph_chunk_entity_relation_clean.graphml")

    graphml_path = Path(graphml_path).expanduser()
    if not graphml_path.exists():
        # clean 없으면 원본으로 폴백
        found = False
        candidate = graphml_path.parent / "graph_chunk_entity_relation.graphml"
        if candidate.exists():
            graphml_path = candidate
            found = True
        if not found:
            raise FileNotFoundError(f"GraphML 파일 없음: {graphml_path}")

    G = nx.read_graphml(str(graphml_path))
    logger.info(f"그래프 로드: {G.number_of_nodes()}노드 / {G.number_of_edges()}엣지 / from {graphml_path.name}")
    return G


def save_graph(G: nx.Graph, path: str | Path) -> Path:
    """GraphML 저장"""
    path = Path(path).expanduser()
    nx.write_graphml(G, str(path))
    logger.info(f"그래프 저장: {G.number_of_nodes()}노드 / {G.number_of_edges()}엣지 → {path}")
    return path


def get_degree_map(G: nx.Graph) -> dict[str, int]:
    """노드 ID → degree 매핑"""
    return {str(n): G.degree(n) for n in G.nodes()}


def filter_by_degree(G: nx.Graph, min_degree: int = 3) -> nx.Graph:
    """degree >= min_degree인 서브그래프 반환"""
    core_nodes = [n for n in G.nodes() if G.degree(n) >= min_degree]
    return G.subgraph(core_nodes).copy()


def get_node(G: nx.Graph, name: str) -> dict | None:
    """노드 이름으로 속성 조회"""
    for n, d in G.nodes(data=True):
        if d.get("entity_id", str(n)) == name:
            return d
    return None


def get_neighbors(G: nx.Graph, name: str, hops: int = 1) -> set[str]:
    """N-hop 이웃 노드 이름 반환"""
    target = None
    for n, d in G.nodes(data=True):
        if d.get("entity_id", str(n)) == name:
            target = n
            break
    if target is None:
        return set()

    visited = {target}
    frontier = {target}
    for _ in range(hops):
        next_frontier = set()
        for node in frontier:
            for neighbor in G.neighbors(node):
                if neighbor not in visited:
                    next_frontier.add(neighbor)
                    visited.add(neighbor)
        frontier = next_frontier

    return {G.nodes[n].get("entity_id", str(n)) for n in visited if n in G.nodes}
