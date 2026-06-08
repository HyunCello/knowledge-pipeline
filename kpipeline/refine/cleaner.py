"""
KG 정제 — 노이즈 제거 + 중복 병합
기존 /tmp/kg_clean.py + kg_clean2.py 통합
"""
import re
import networkx as nx
from collections import defaultdict, Counter
from .loader import save_graph


# ── 노이즈 패턴 ──
NOISE_PATTERNS = {
    "filename": re.compile(r'^[a-zA-Z0-9_-]+\.(py|js|ts|json|yaml|yml|md|txt|csv|log|sh|sql|toml|cfg|ini|env|lock|html|css|svg|png|jpg|jpeg|gif|pdf|zip|tar|gz|so|dylib|dll|o|a|exe)$'),
    "status_value": re.compile(r'^(true|false|null|none|0|1|yes|no|ok|error|success|pending|active|inactive|enabled|disabled|running|stopped|completed|failed)$', re.I),
    "report_only": re.compile(r'^(report|summary|overview|log|output|result|data|info|status|test|debug|trace|warning|notice|note|comment|error|exception)$', re.I),
    "filepath": re.compile(r'^(/|~|\.|\.\.|\\\\|[A-Za-z]:)', re.I),
    "short_hex": re.compile(r'^0x[0-9a-fA-F]+$'),
    "pure_number": re.compile(r'^[0-9.]+$'),
}

# ── 의미적 병합 매핑 ──
SEMANTIC_MERGE_MAP = {
    # 김유현 분신
    "김유현": ["김 유현", "Kim Yuhyeon", "yuhyun", "YUHYUN", "유현", "kim yuhyeon"],
    # 하비 분신
    "하비": ["HaVi", "havi", "HAVI"],
    # ALICE DAIM 변종
    "ALICE DAIM": ["alice_daim", "ALICE-DAIM", "alice daim", "Alice DAIM", "Alice Daim", "ALICE D.A.I.M", "alice-daim", "alice_daim_system", "ALICE-DAIM-SYSTEM", "ALICE_DAIM_SYSTEM"],
    # SW2 변종
    "SW2": ["SW2 팀", "SW-2", "sw2", "SW2팀"],
    # AROBOT 변종
    "AROBOT": ["arobot", "A-Robot", "a-robot", "A.Robot"],
}


def detect_noise(name: str) -> str | None:
    """노이즈 타입 감지"""
    if not name or len(name.strip()) < 2:
        return "empty"
    for ntype, pattern in NOISE_PATTERNS.items():
        if pattern.match(name.strip()):
            return ntype
    return None


def clean_graph(G: nx.Graph, verbose: bool = True) -> tuple[nx.Graph, dict]:
    """
    1차 정제: 노이즈 제거 + 소문자 기준 중복 병합
    Returns: (cleaned_graph, stats_dict)
    """
    stats = {"noise_removed": 0, "noise_types": Counter(), "merged_groups": 0, "merged_nodes": 0}

    # 1. 노이즈 제거
    noise_nodes = []
    for n, d in G.nodes(data=True):
        name = d.get("entity_id", str(n))
        noise_type = detect_noise(name)
        if noise_type:
            noise_nodes.append(n)
            stats["noise_removed"] += 1
            stats["noise_types"][noise_type] += 1

    for n in noise_nodes:
        G.remove_node(n)

    if verbose:
        print(f"노이즈 제거: {stats['noise_removed']}개")
        for ntype, cnt in stats["noise_types"].most_common():
            print(f"  {ntype}: {cnt}개")

    # 2. 소문자 기준 중복 병합
    lower_map = defaultdict(list)  # lowercase → [(node_id, entity_id)]
    for n, d in G.nodes(data=True):
        name = d.get("entity_id", str(n))
        lower_map[name.lower()].append((n, name))

    merged_groups = 0
    merged_nodes = 0
    for lower_name, entries in lower_map.items():
        if len(entries) > 1:
            # 가장 긴 이름(가장 풍부한 정보)을 대표로
            entries.sort(key=lambda x: len(x[1]), reverse=True)
            keep_node, keep_name = entries[0]
            for remove_node, _ in entries[1:]:
                # 엣지 이관
                for neighbor in list(G.neighbors(remove_node)):
                    if neighbor != keep_node:
                        edge_data = G.get_edge_data(remove_node, neighbor)
                        if not G.has_edge(keep_node, neighbor):
                            G.add_edge(keep_node, neighbor, **(edge_data or {}))
                G.remove_node(remove_node)
                merged_nodes += 1
            merged_groups += 1

    stats["merged_groups"] = merged_groups
    stats["merged_nodes"] = merged_nodes

    if verbose:
        print(f"소문자 병합: {merged_groups}그룹 / {merged_nodes}노드")
        print(f"정제 후: {G.number_of_nodes()}노드 / {G.number_of_edges()}엣지")

    return G, stats


def semantic_merge(G: nx.Graph, merge_map: dict | None = None, verbose: bool = True) -> tuple[nx.Graph, dict]:
    """
    2차 정제: 의미적 수동 병합
    """
    if merge_map is None:
        merge_map = SEMANTIC_MERGE_MAP

    stats = {"merged_groups": 0, "merged_nodes": 0}

    # 이름 → 노드 매핑 (현재 그래프에 존재하는 노드만)
    def _build_name_index(graph: nx.Graph) -> dict[str, object]:
        idx = {}
        for n, d in graph.nodes(data=True):
            name = d.get("entity_id", str(n))
            idx[name] = n
            lower = name.lower()
            if lower not in idx:  # 정확한 이름 우선
                idx[lower] = n
        return idx

    for canonical, variants in merge_map.items():
        # 각 그룹 처리 전마다 인덱스 재구축 (앞서 삭제된 노드 반영)
        name_to_node = _build_name_index(G)

        # 대표 노드 찾기
        canonical_node = name_to_node.get(canonical) or name_to_node.get(canonical.lower())
        if canonical_node is None:
            continue

        merged_in_group = 0
        for variant in variants:
            # 그래프에 여전히 존재하는지 확인
            name_to_node = _build_name_index(G)
            variant_node = name_to_node.get(variant) or name_to_node.get(variant.lower())
            if variant_node is None or variant_node == canonical_node:
                continue
            # canonical_node도 여전히 존재하는지 확인
            if not G.has_node(canonical_node):
                break

            # 엣지 이관
            for neighbor in list(G.neighbors(variant_node)):
                if neighbor != canonical_node and not G.has_edge(canonical_node, neighbor):
                    edge_data = G.get_edge_data(variant_node, neighbor)
                    G.add_edge(canonical_node, neighbor, **(edge_data or {}))

            G.remove_node(variant_node)
            merged_in_group += 1
            stats["merged_nodes"] += 1

        if merged_in_group > 0:
            stats["merged_groups"] += 1

    if verbose:
        print(f"의미적 병합: {stats['merged_groups']}그룹 / {stats['merged_nodes']}노드")
        print(f"정제 후: {G.number_of_nodes()}노드 / {G.number_of_edges()}엣지")

    return G, stats


def full_clean(G: nx.Graph, output_path: str | None = None, verbose: bool = True) -> tuple[nx.Graph, dict]:
    """
    전체 정제 파이프라인 (1차 + 2차)
    """
    if verbose:
        print(f"입력: {G.number_of_nodes()}노드 / {G.number_of_edges()}엣지")

    G, stats1 = clean_graph(G, verbose=verbose)
    G, stats2 = semantic_merge(G, verbose=verbose)

    stats = {
        "noise_removed": stats1["noise_removed"],
        "dedup_merged": stats1["merged_nodes"] + stats2["merged_nodes"],
        "final_nodes": G.number_of_nodes(),
        "final_edges": G.number_of_edges(),
    }

    if output_path:
        save_graph(G, output_path)

    return G, stats
