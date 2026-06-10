"""
KG N-hop 검색 — KG²RAG
NetworkX 그래프에서 엔티티 주변 N-hop 서브그래프 검색

스코어링:
- 직접 매칭 노드: 1.0 + degree/total 보너스 (항상 이웃보다 높음)
- 1-hop 이웃: degree/total_nodes

캐시:
- 파일 mtime 감지 → GraphML이 수정되면 자동 리로드
- 게이트웨이 재시작 없이 KG 변경 즉시 반영
"""
import os
import networkx as nx
from ..common.config import get_config
from .types import SearchResult


# ── 그래프 캐시 (mtime 기반 자동 무효화) ──
_graph_cache: dict[str, nx.Graph] = {}
_graph_mtime: dict[str, float] = {}


def _load_graph() -> nx.Graph:
    """GraphML 파일을 캐시하되, 파일이 수정되면 자동 리로드"""
    config = get_config()
    workspace = config.paths.resolved("lightrag_workspace")

    # clean → 원본 순서로 시도
    for suffix in ["_clean", ""]:
        graph_path = workspace / f"graph_chunk_entity_relation{suffix}.graphml"
        if graph_path.exists():
            cache_key = str(graph_path)

            # mtime 체크
            try:
                current_mtime = os.path.getmtime(graph_path)
            except OSError:
                current_mtime = 0.0

            cached_mtime = _graph_mtime.get(cache_key, 0.0)

            if cache_key not in _graph_cache or current_mtime > cached_mtime:
                _graph_cache[cache_key] = nx.read_graphml(str(graph_path))
                _graph_mtime[cache_key] = current_mtime

            return _graph_cache[cache_key]

    # 파일이 없으면 빈 그래프
    return nx.Graph()


def invalidate_graph_cache() -> None:
    """그래프 캐시 강제 무효화 (필요 시 수동 호출)"""
    _graph_cache.clear()
    _graph_mtime.clear()


def graph_search(query_entities: list[str], max_hops: int = 1, top_k: int = 10) -> list[SearchResult]:
    """NetworkX 그래프에서 엔티티 주변 N-hop 서브그래프 검색

    스코어링 전략:
    - 직접 매칭 노드: 1.0 + (degree / total_nodes) 보너스
      → 항상 이웃 노드보다 높은 점수
    - 1-hop 이웃: degree / total_nodes
      → 관련성이 낮더라도 그래프 중심성으로 순위 결정
    """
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

    # 관계 정보 추출 + 스코어링
    results = []
    seen = set()
    total = max(G.number_of_nodes(), 1)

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
            is_matched = node_id in matched_nodes

            if is_matched:
                # 매칭 노드: 1.0 기본 + degree 보너스
                score = 1.0 + (float(degree) / total)
            else:
                # 이웃 노드: degree 비율만 (항상 < 1.0)
                score = float(degree) / total

            results.append(SearchResult(
                doc_id=f"entity_{node_id}",
                content=content[:500],
                score=score,
                source="kg",
                metadata={"degree": degree, "entity_name": entity_name, "is_matched": is_matched},
            ))

    results.sort(key=lambda x: x.score, reverse=True)
    return results[:top_k]
