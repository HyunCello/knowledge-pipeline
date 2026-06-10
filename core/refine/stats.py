"""
KG 통계 — degree 분포, 타입별 집계
"""
import networkx as nx
from collections import Counter, defaultdict
from .loader import load_graph


def degree_distribution(G: nx.Graph) -> dict:
    """
    degree 분포 통계
    Returns: {degree: count, ...} + 요약
    """
    degs = [G.degree(n) for n in G.nodes()]
    dist = Counter(degs)

    return {
        "total_nodes": G.number_of_nodes(),
        "total_edges": G.number_of_edges(),
        "min_degree": min(degs) if degs else 0,
        "max_degree": max(degs) if degs else 0,
        "mean_degree": sum(degs) / len(degs) if degs else 0,
        "distribution": dict(sorted(dist.items())),
        "cumulative": {
            "deg_0": sum(1 for d in degs if d == 0),
            "deg_le_1": sum(1 for d in degs if d <= 1),
            "deg_le_2": sum(1 for d in degs if d <= 2),
            "deg_ge_3": sum(1 for d in degs if d >= 3),
            "deg_ge_5": sum(1 for d in degs if d >= 5),
            "deg_ge_10": sum(1 for d in degs if d >= 10),
        },
    }


def type_distribution(G: nx.Graph) -> dict:
    """
    entity_type별 통계
    Returns: {type: {count, avg_degree, top_entities}}
    """
    type_nodes = defaultdict(list)
    for n, d in G.nodes(data=True):
        etype = d.get("entity_type", "unknown")
        name = d.get("entity_id", str(n))
        deg = G.degree(n)
        type_nodes[etype].append((name, deg))

    result = {}
    for etype, nodes in sorted(type_nodes.items()):
        nodes.sort(key=lambda x: -x[1])
        result[etype] = {
            "count": len(nodes),
            "avg_degree": sum(d for _, d in nodes) / len(nodes),
            "top_5": nodes[:5],
        }

    return result


def print_stats(G: nx.Graph):
    """통계 출력"""
    deg_stats = degree_distribution(G)
    type_stats = type_distribution(G)

    print(f"=== KG 통계 ===")
    print(f"노드: {deg_stats['total_nodes']}, 엣지: {deg_stats['total_edges']}")
    print(f"degree: min={deg_stats['min_degree']}, max={deg_stats['max_degree']}, mean={deg_stats['mean_degree']:.1f}")
    print(f"\n--- degree 누적 ---")
    for key, val in deg_stats["cumulative"].items():
        print(f"  {key}: {val}개")
    print(f"\n--- entity_type별 ---")
    for etype, info in type_stats.items():
        top_names = ", ".join(f"{n}({d})" for n, d in info["top_5"][:3])
        print(f"  {etype}: {info['count']}개 (avg_deg={info['avg_degree']:.1f}, top: {top_names})")
