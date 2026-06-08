"""
KG N-hop 검색 — KG²RAG
NetworkX 그래프에서 엔티티 주변 N-hop 서브그래프 검색

Critical 버그 수정:
- 매 쿼리마다 nx.read_graphml() 디스크 재로드 → 싱글톤 캐싱 (최초 1회만 로드)
"""
import networkx as nx
from ..common.config import get_config
from .types import SearchResult


# ── 그래프 싱글톤 캐시 ──
_graph_cache: dict[str, nx.Graph] = {}


def _load_graph() -> nx.Graph:
    """GraphML 파일을 최초 1회만 로드하여 캐시"""
    config = get_config()
    workspace = config.paths.resolved("lightrag_workspace")

    # clean2 → clean → 원본 순서로 시도
    for suffix in ["_clean2", "_clean", ""]:
        graph_path = workspace / f"graph_chunk_entity_relation{suffix}.graphml"
        if graph_path.exists():
            cache_key = str(graph_path)
            if cache_key not in _graph_cache:
                _graph_cache[cache_key] = nx.read_graphml(str(graph_path))
            return _graph_cache[cache_key]

    # 파일이 없으면 빈 그래프
    return nx.Graph()


def invalidate_graph_cache() -> None:
    """그래프 캐시 무효화 (그래프 갱신 후 호출)"""
    _graph_cache.clear()


def graph_search(query_entities: list[str], max_hops: int = 2, top_k: int = 10) -> list[SearchResult]:
    """NetworkX 그래프에서 엔티티 주변 N-hop 서브그래프 검색"""
    G = _load_graph()
    if G.number_of_nodes() == 0:
        return []

    # 엔티티 매칭
    matched_nodes = set()
    for node_id, data in G.nodes(data=True):
        node_name = data.get("entity_id", str(node_id)).lower()
        for qe in query_entities:
            if qe.lower() in node_name or node_name in qe.lower():
                matched_nodes.add(node_id)

    if not matched_nodes:
        return []

    # N-hop 탐색
    subgraph_nodes = set(matched_nodes)
    frontier = matched_nodes
    for _ in range(max_hops):
        next_frontier = set()
        for node in frontier:
            for neighbor in G.neighbors(node):
                if neighbor not in subgraph_nodes:
                    next_frontier.add(neighbor)
                    subgraph_nodes.add(neighbor)
        frontier = next_frontier

    # 관계 정보 추출
    results = []
    seen = set()
    for node_id in list(subgraph_nodes)[:top_k * 3]:
        data = G.nodes[node_id]
        entity_name = data.get("entity_id", str(node_id))
        description = data.get("description", "")

        relations = []
        for src, tgt, edge_data in G.edges(node_id, data=True):
            neighbor = tgt if src == node_id else src
            target_name = G.nodes[neighbor].get("entity_id", str(neighbor)) if neighbor in G.nodes else str(neighbor)
            rel_desc = edge_data.get("relation", "") or edge_data.get("description", "")
            relations.append(f"→ [{edge_data.get('relation', 'related')}] {target_name}: {str(rel_desc)[:80]}")

        content = f"{entity_name}: {str(description)[:200]}"
        if relations:
            content += "\n" + "\n".join(relations[:5])

        if entity_name not in seen:
            seen.add(entity_name)
            degree = G.degree(node_id)
            results.append(SearchResult(
                doc_id=f"entity_{node_id}",
                content=content[:500],
                score=float(degree) / max(G.number_of_nodes(), 1),
                source="kg"
            ))

    results.sort(key=lambda x: x.score, reverse=True)
    return results[:top_k]
