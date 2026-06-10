"""
KG origin/confidence 어노테이터 — 노드/엣지에 출처와 신뢰도 속성 부여

Design:
- origin: 노드/엣지가 어디서 왔는지 추적 (slack/linear/notion/wiki/manual 등)
- confidence: 신뢰도 0.0~1.0 (자동 계산 + 수동 오버라이드)
- 기존 source_id/file_path에서 origin 추론 + 부족한 정보 보강

Node 속성 (신규):
  origin: str          — 주 출처 ("slack" | "linear" | "notion" | "wiki" | "llm_extract" | "manual")
  origins: str         — JSON 배열, 복수 출처 ["slack","linear"]
  confidence: float     — 0.0~1.0 (기본 자동계산)
  confidence_reason: str — 신뢰도 산출 근거

Edge 속성 (신규):
  origin: str          — 주 출처
  confidence: float     — 0.0~1.0

Confidence 자동 계산 로직:
  - degree 기반: degree >= 5 → 0.9, degree >= 3 → 0.7, degree >= 1 → 0.5, degree 0 → 0.3
  - source 기반: 복수 소스(source_id 개수) → +0.1 (최대 0.2)
  - type 기반: person/organization → +0.05 (검증 가능한 엔티티)
  - 수동 오버라이드: confidence_overrides dict로 개별 노드/엣지 값 덮어쓰기
"""
import json
import networkx as nx
from collections import Counter, defaultdict
from .loader import save_graph
from . import logger


# ── Origin 추론 ──

ORIGIN_KEYWORDS = {
    "slack": ["slack", "channel:", "thread_", "msg_", "0_arobot", "00_general", "02_"],
    "linear": ["SW2-", "SW1-", "IT-", "HR-", "PD-", "linear", "issue"],
    "notion": ["notion", "page_", "db_"],
    "wiki": ["wiki/", "HyunCello_WIKI"],
}


def infer_origin_from_source_id(source_id: str | None) -> str:
    """source_id 문자열에서 origin 추론"""
    if not source_id:
        return "unknown"
    lower = source_id.lower()
    for origin, keywords in ORIGIN_KEYWORDS.items():
        for kw in keywords:
            if kw.lower() in lower:
                return origin
    return "llm_extract"


def infer_origin_from_entity_id(entity_id: str) -> str | None:
    """entity_id 패턴에서 origin 추론 (source_id가 없을 때 보조)"""
    if not entity_id:
        return None
    # Linear 이슈 패턴
    import re
    if re.match(r'^(SW[12]-|IT-|HR-|PD-)', entity_id):
        return "linear"
    return None


def extract_source_count(source_id: str | None) -> int:
    """source_id에서 <SEP> 구분자로 연결된 소스 개수 반환"""
    if not source_id:
        return 0
    return len([s for s in source_id.split("<SEP>") if s.strip()])


# ── Confidence 계산 ──

HIGH_CONFIDENCE_TYPES = {"person", "organization", "team", "project"}


def compute_confidence(
    degree: int,
    source_count: int,
    entity_type: str,
    entity_id: str,
) -> tuple[float, str]:
    """
    노드 신뢰도 자동 계산
    Returns: (confidence, reason)
    """
    reasons = []
    score = 0.0

    # 1. degree 기반 (0.0 ~ 0.5)
    if degree >= 10:
        score += 0.5
        reasons.append(f"degree={degree}(high)")
    elif degree >= 5:
        score += 0.4
        reasons.append(f"degree={degree}(med-high)")
    elif degree >= 3:
        score += 0.3
        reasons.append(f"degree={degree}(med)")
    elif degree >= 1:
        score += 0.2
        reasons.append(f"degree={degree}(low)")
    else:
        score += 0.1
        reasons.append("degree=0(isolated)")

    # 2. source_count 기반 (0.0 ~ 0.3)
    if source_count >= 5:
        score += 0.3
        reasons.append(f"sources={source_count}(rich)")
    elif source_count >= 3:
        score += 0.2
        reasons.append(f"sources={source_count}(multi)")
    elif source_count >= 2:
        score += 0.1
        reasons.append(f"sources={source_count}(dual)")

    # 3. type 기반 (+0.1)
    if entity_type in HIGH_CONFIDENCE_TYPES:
        score += 0.1
        reasons.append(f"type={entity_type}(verifiable)")

    # 4. entity_id 품질 — 너무 짧거나 노이즈면 패널티
    if entity_id and len(entity_id) >= 2:
        score += 0.1
        reasons.append("id_valid")
    else:
        reasons.append("id_short")

    # clamp
    score = max(0.0, min(1.0, score))
    return round(score, 2), "; ".join(reasons)


def compute_edge_confidence(
    weight: float,
    source_count: int,
) -> tuple[float, str]:
    """
    엣지 신뢰도 자동 계산
    Returns: (confidence, reason)
    """
    reasons = []
    score = 0.3  # base

    # weight 기반
    if weight >= 2.0:
        score += 0.4
        reasons.append(f"weight={weight}(strong)")
    elif weight >= 1.0:
        score += 0.2
        reasons.append(f"weight={weight}(normal)")
    else:
        score += 0.1
        reasons.append(f"weight={weight}(weak)")

    # source_count 기반
    if source_count >= 3:
        score += 0.2
        reasons.append(f"sources={source_count}(multi)")
    elif source_count >= 2:
        score += 0.1
        reasons.append(f"sources={source_count}(dual)")

    score = max(0.0, min(1.0, score))
    return round(score, 2), "; ".join(reasons)


# ── 메인 어노테이션 ──

def annotate_graph(
    G: nx.Graph,
    confidence_overrides: dict | None = None,
    origin_overrides: dict | None = None,
    verbose: bool = True,
) -> tuple[nx.Graph, dict]:
    """
    그래프 노드/엣지에 origin + confidence 속성 추가

    Args:
        G: NetworkX 그래프
        confidence_overrides: {entity_id: float} 수동 신뢰도 덮어쓰기
        origin_overrides: {entity_id: str} 수동 출처 덮어쓰기
        verbose: 진행 출력

    Returns:
        (annotated_graph, stats)
    """
    if confidence_overrides is None:
        confidence_overrides = {}
    if origin_overrides is None:
        origin_overrides = {}

    stats = {
        "nodes_annotated": 0,
        "edges_annotated": 0,
        "origin_distribution": Counter(),
        "confidence_distribution": {"high": 0, "medium": 0, "low": 0},
    }

    # ── 노드 어노테이션 ──
    for node_id, data in G.nodes(data=True):
        entity_id = data.get("entity_id", str(node_id))
        entity_type = data.get("entity_type", "unknown")
        source_id = data.get("source_id", "")
        degree = G.degree(node_id)

        # origin 추론
        origin = infer_origin_from_source_id(source_id)
        if origin == "llm_extract":
            alt = infer_origin_from_entity_id(entity_id)
            if alt:
                origin = alt

        # 수동 오버라이드
        if entity_id in origin_overrides:
            origin = origin_overrides[entity_id]

        # origins: 복수 출처 추론 (source_id 내 <SEP> 분리)
        source_ids = [s.strip() for s in source_id.split("<SEP>") if s.strip()]
        origins_set = {origin}
        for sid in source_ids:
            inferred = infer_origin_from_source_id(sid)
            if inferred != "llm_extract":
                origins_set.add(inferred)
        origins = json.dumps(sorted(origins_set), ensure_ascii=False)

        # confidence
        source_count = extract_source_count(source_id)
        confidence, reason = compute_confidence(degree, source_count, entity_type, entity_id)

        # 수동 confidence 오버라이드
        if entity_id in confidence_overrides:
            confidence = confidence_overrides[entity_id]
            reason = "manual_override"

        # 속성 부여
        data["origin"] = origin
        data["origins"] = origins
        data["confidence"] = confidence
        data["confidence_reason"] = reason

        stats["nodes_annotated"] += 1
        stats["origin_distribution"][origin] += 1
        if confidence >= 0.7:
            stats["confidence_distribution"]["high"] += 1
        elif confidence >= 0.4:
            stats["confidence_distribution"]["medium"] += 1
        else:
            stats["confidence_distribution"]["low"] += 1

    # ── 엣지 어노테이션 ──
    for src, tgt, data in G.edges(data=True):
        source_id = data.get("source_id", "")
        weight = float(data.get("weight", 1.0))
        source_count = extract_source_count(source_id)

        # origin: 엣지는 연결 노드 중 신뢰도 높은 쪽을 따라감
        src_data = G.nodes.get(src, {})
        tgt_data = G.nodes.get(tgt, {})
        src_origin = src_data.get("origin", "unknown")
        tgt_origin = tgt_data.get("origin", "unknown")

        # 양쪽 노드의 origin이 같으면 그대로, 다르면 "mixed"
        if src_origin == tgt_origin:
            edge_origin = src_origin
        elif src_origin != "unknown" and tgt_origin != "unknown":
            edge_origin = "mixed"
        else:
            edge_origin = src_origin or tgt_origin or "unknown"

        # confidence
        confidence, reason = compute_edge_confidence(weight, source_count)

        data["origin"] = edge_origin
        data["confidence"] = confidence

        stats["edges_annotated"] += 1

    if verbose:
        print(f"노드 어노테이션: {stats['nodes_annotated']}개")
        print(f"엣지 어노테이션: {stats['edges_annotated']}개")
        print(f"\n--- Origin 분포 ---")
        for origin, count in stats["origin_distribution"].most_common():
            print(f"  {origin}: {count}개")
        print(f"\n--- Confidence 분포 ---")
        cd = stats["confidence_distribution"]
        print(f"  high (≥0.7): {cd['high']}개")
        print(f"  medium (0.4~0.7): {cd['medium']}개")
        print(f"  low (<0.4): {cd['low']}개")

    return G, stats


def filter_by_confidence(G: nx.Graph, min_confidence: float = 0.5) -> nx.Graph:
    """confidence >= min_confidence인 노드만 포함하는 서브그래프 반환"""
    core_nodes = [
        n for n in G.nodes()
        if G.nodes[n].get("confidence", 0.0) >= min_confidence
    ]
    return G.subgraph(core_nodes).copy()


def filter_by_origin(G: nx.Graph, origins: list[str]) -> nx.Graph:
    """지정된 origin 중 하나에 해당하는 노드만 포함"""
    origin_set = set(origins)
    filtered_nodes = [
        n for n in G.nodes()
        if G.nodes[n].get("origin", "unknown") in origin_set
    ]
    return G.subgraph(filtered_nodes).copy()
