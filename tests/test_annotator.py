"""
hyuncello_kg.core.refine.annotator 모듈 테스트
— origin 추론, confidence 계산, annotate_graph, filter_by_confidence/origin
"""
import json
import pytest
import networkx as nx
from hyuncello_kg.core.refine.annotator import (
    infer_origin_from_source_id,
    infer_origin_from_entity_id,
    extract_source_count,
    compute_confidence,
    compute_edge_confidence,
    annotate_graph,
    filter_by_confidence,
    filter_by_origin,
)


# ── helpers ──

def _make_graph(nodes: list[dict], edges: list[tuple] | None = None) -> nx.Graph:
    """테스트용 그래프 생성
    nodes: [{"id": "A", "entity_id": "A", "entity_type": "person", "source_id": "..."}, ...]
    edges: [("A", "B", {"weight": 1.0, "source_id": "..."}), ...]
    """
    G = nx.Graph()
    for n in nodes:
        node_id = n.pop("id")
        G.add_node(node_id, **n)
    if edges:
        for src, tgt, data in edges:
            G.add_edge(src, tgt, **data)
    return G


# ── infer_origin_from_source_id ──

class TestInferOriginFromSourceId:
    def test_slack_channel(self):
        assert infer_origin_from_source_id("doc-abc#slack-channel:msg") == "slack"

    def test_slack_thread_prefix(self):
        assert infer_origin_from_source_id("thread_12345") == "slack"

    def test_linear_issue(self):
        assert infer_origin_from_source_id("SW2-105-related-doc") == "linear"

    def test_notion_page(self):
        assert infer_origin_from_source_id("notion_page_abc") == "notion"

    def test_wiki(self):
        assert infer_origin_from_source_id("wiki/concepts/alice") == "wiki"

    def test_unknown_returns_llm_extract(self):
        assert infer_origin_from_source_id("doc-xyz123chunk001") == "llm_extract"

    def test_empty_string(self):
        assert infer_origin_from_source_id("") == "unknown"

    def test_none(self):
        assert infer_origin_from_source_id(None) == "unknown"


# ── infer_origin_from_entity_id ──

class TestInferOriginFromEntityId:
    def test_sw2_prefix(self):
        assert infer_origin_from_entity_id("SW2-104") == "linear"

    def test_it_prefix(self):
        assert infer_origin_from_entity_id("IT-17") == "linear"

    def test_hr_prefix(self):
        assert infer_origin_from_entity_id("HR-1") == "linear"

    def test_pd_prefix(self):
        assert infer_origin_from_entity_id("PD-5") == "linear"

    def test_person_name_returns_none(self):
        # 김유현은 패턴 매칭 안됨 → None
        assert infer_origin_from_entity_id("김유현") is None

    def test_empty(self):
        assert infer_origin_from_entity_id("") is None


# ── extract_source_count ──

class TestExtractSourceCount:
    def test_single(self):
        assert extract_source_count("doc-abc") == 1

    def test_multiple_sep(self):
        assert extract_source_count("doc-a<SEP>doc-b<SEP>doc-c") == 3

    def test_empty(self):
        assert extract_source_count("") == 0

    def test_none(self):
        assert extract_source_count(None) == 0

    def test_trailing_sep(self):
        assert extract_source_count("doc-a<SEP>") == 1


# ── compute_confidence ──

class TestComputeConfidence:
    def test_high_degree_many_sources(self):
        conf, reason = compute_confidence(degree=12, source_count=6, entity_type="person", entity_id="김유현")
        assert conf >= 0.8
        assert "degree=" in reason

    def test_isolated_node(self):
        conf, reason = compute_confidence(degree=0, source_count=0, entity_type="unknown", entity_id="x")
        assert conf <= 0.5

    def test_medium_node(self):
        conf, reason = compute_confidence(degree=3, source_count=2, entity_type="artifact", entity_id="SW2-105")
        assert 0.4 <= conf <= 0.8

    def test_person_type_boost(self):
        conf_p, _ = compute_confidence(degree=3, source_count=1, entity_type="person", entity_id="Alice")
        conf_a, _ = compute_confidence(degree=3, source_count=1, entity_type="unknown", entity_id="Alice")
        assert conf_p > conf_a  # person 타입이 더 높아야 함

    def test_short_id_penalty(self):
        # entity_id 길이 2 이상이면 +0.1, 아니면 패널티
        conf_long, _ = compute_confidence(degree=3, source_count=1, entity_type="unknown", entity_id="Alice")
        conf_short, _ = compute_confidence(degree=3, source_count=1, entity_type="unknown", entity_id="A")
        assert conf_long > conf_short

    def test_confidence_bounded(self):
        # 아무리 높아도 1.0 초과 불가
        conf, _ = compute_confidence(degree=100, source_count=100, entity_type="person", entity_id="TestEntity")
        assert conf <= 1.0

    def test_confidence_non_negative(self):
        conf, _ = compute_confidence(degree=0, source_count=0, entity_type="unknown", entity_id="")
        assert conf >= 0.0

    def test_reason_contains_degree(self):
        _, reason = compute_confidence(degree=5, source_count=2, entity_type="person", entity_id="Test")
        assert "degree=" in reason


# ── compute_edge_confidence ──

class TestComputeEdgeConfidence:
    def test_strong_weight(self):
        conf, reason = compute_edge_confidence(weight=3.0, source_count=1)
        assert conf >= 0.6
        assert "weight=" in reason

    def test_weak_weight(self):
        conf, _ = compute_edge_confidence(weight=0.5, source_count=0)
        assert conf < 0.7

    def test_multi_source_boost(self):
        conf_multi, _ = compute_edge_confidence(weight=1.0, source_count=4)
        conf_single, _ = compute_edge_confidence(weight=1.0, source_count=1)
        assert conf_multi > conf_single

    def test_bounded(self):
        conf, _ = compute_edge_confidence(weight=999.0, source_count=100)
        assert conf <= 1.0


# ── annotate_graph ──

class TestAnnotateGraph:
    def test_basic_annotation(self):
        G = _make_graph([
            {"id": "A", "entity_id": "김유현", "entity_type": "person",
             "source_id": "doc-slack-channel-abc<SEP>doc-linear-SW2-105", "file_path": "unknown_source", "created_at": 0, "truncate": ""},
            {"id": "B", "entity_id": "SW2-105", "entity_type": "artifact",
             "source_id": "doc-linear-issue", "file_path": "unknown_source", "created_at": 0, "truncate": ""},
        ], [("A", "B", {"weight": 1.0, "description": "assigned", "source_id": "doc-linear", "file_path": "unknown_source", "created_at": 0})])

        G, stats = annotate_graph(G, verbose=False)

        # 노드 속성 확인
        assert "origin" in G.nodes["A"]
        assert "confidence" in G.nodes["A"]
        assert "origins" in G.nodes["A"]
        assert "confidence_reason" in G.nodes["A"]

        # 김유현: source_id에 slack + linear 키워드 → origins에 둘 다
        origins_a = json.loads(G.nodes["A"]["origins"])
        assert "slack" in origins_a
        assert "linear" in origins_a

        # SW2-105: linear
        assert G.nodes["B"]["origin"] == "linear"

        # 엣지도 어노테이션 됨
        edge_data = G.edges["A", "B"]
        assert "origin" in edge_data
        assert "confidence" in edge_data

    def test_stats_returned(self):
        G = _make_graph([
            {"id": "X", "entity_id": "Test", "entity_type": "unknown",
             "source_id": "doc-abc", "file_path": "unknown_source", "created_at": 0, "truncate": ""},
        ])
        _, stats = annotate_graph(G, verbose=False)
        assert stats["nodes_annotated"] == 1
        assert "origin_distribution" in stats
        assert "confidence_distribution" in stats

    def test_confidence_override(self):
        G = _make_graph([
            {"id": "X", "entity_id": "LowTrust", "entity_type": "unknown",
             "source_id": "", "file_path": "unknown_source", "created_at": 0, "truncate": ""},
        ])
        G, _ = annotate_graph(G, confidence_overrides={"LowTrust": 0.99}, verbose=False)
        assert G.nodes["X"]["confidence"] == 0.99
        assert G.nodes["X"]["confidence_reason"] == "manual_override"

    def test_origin_override(self):
        G = _make_graph([
            {"id": "X", "entity_id": "MyEntity", "entity_type": "unknown",
             "source_id": "doc-abc", "file_path": "unknown_source", "created_at": 0, "truncate": ""},
        ])
        G, _ = annotate_graph(G, origin_overrides={"MyEntity": "manual"}, verbose=False)
        assert G.nodes["X"]["origin"] == "manual"

    def test_mixed_edge_origin(self):
        G = _make_graph([
            {"id": "A", "entity_id": "A", "entity_type": "person",
             "source_id": "doc-slack", "file_path": "f", "created_at": 0, "truncate": ""},
            {"id": "B", "entity_id": "B", "entity_type": "artifact",
             "source_id": "doc-linear", "file_path": "f", "created_at": 0, "truncate": ""},
        ], [("A", "B", {"weight": 1.0, "source_id": "doc-x", "file_path": "f", "created_at": 0})])

        G, _ = annotate_graph(G, verbose=False)
        # A → slack, B → linear → 엣지는 "mixed"
        assert G.edges["A", "B"]["origin"] == "mixed"

    def test_same_origin_edge(self):
        G = _make_graph([
            {"id": "A", "entity_id": "A", "entity_type": "person",
             "source_id": "doc-linear-1", "file_path": "f", "created_at": 0, "truncate": ""},
            {"id": "B", "entity_id": "SW2-99", "entity_type": "artifact",
             "source_id": "doc-linear-2", "file_path": "f", "created_at": 0, "truncate": ""},
        ], [("A", "B", {"weight": 1.0, "source_id": "doc-linear-3", "file_path": "f", "created_at": 0})])

        G, _ = annotate_graph(G, verbose=False)
        # 둘 다 linear → 엣지도 linear
        assert G.edges["A", "B"]["origin"] == "linear"


# ── filter_by_confidence ──

class TestFilterByConfidence:
    def _annotated_graph(self):
        """3개 노드, confidence 다르게 세팅"""
        G = nx.Graph()
        G.add_node("high", entity_id="high", entity_type="person", source_id="doc-a<SEP>doc-b<SEP>doc-c",
                    origin="slack", origins='["slack"]', confidence=0.9, confidence_reason="test")
        G.add_node("med", entity_id="med", entity_type="unknown", source_id="doc-d",
                    origin="llm_extract", origins='["llm_extract"]', confidence=0.5, confidence_reason="test")
        G.add_node("low", entity_id="low", entity_type="unknown", source_id="",
                    origin="llm_extract", origins='["llm_extract"]', confidence=0.2, confidence_reason="test")
        G.add_edge("high", "med", weight=1.0, origin="slack", confidence=0.5)
        G.add_edge("med", "low", weight=1.0, origin="llm_extract", confidence=0.3)
        return G

    def test_filter_high_only(self):
        G = self._annotated_graph()
        filtered = filter_by_confidence(G, min_confidence=0.8)
        assert "high" in filtered.nodes()
        assert "med" not in filtered.nodes()
        assert "low" not in filtered.nodes()

    def test_filter_medium(self):
        G = self._annotated_graph()
        filtered = filter_by_confidence(G, min_confidence=0.4)
        assert "high" in filtered.nodes()
        assert "med" in filtered.nodes()
        assert "low" not in filtered.nodes()

    def test_filter_all_pass(self):
        G = self._annotated_graph()
        filtered = filter_by_confidence(G, min_confidence=0.0)
        assert filtered.number_of_nodes() == 3

    def test_filter_none_pass(self):
        G = self._annotated_graph()
        filtered = filter_by_confidence(G, min_confidence=1.0)
        assert filtered.number_of_nodes() == 0


# ── filter_by_origin ──

class TestFilterByOrigin:
    def _annotated_graph(self):
        G = nx.Graph()
        G.add_node("s1", entity_id="s1", origin="slack", confidence=0.8, confidence_reason="t")
        G.add_node("s2", entity_id="s2", origin="slack", confidence=0.7, confidence_reason="t")
        G.add_node("l1", entity_id="l1", origin="linear", confidence=0.9, confidence_reason="t")
        G.add_node("n1", entity_id="n1", origin="notion", confidence=0.6, confidence_reason="t")
        return G

    def test_single_origin(self):
        G = self._annotated_graph()
        f = filter_by_origin(G, ["slack"])
        assert set(f.nodes()) == {"s1", "s2"}

    def test_multiple_origins(self):
        G = self._annotated_graph()
        f = filter_by_origin(G, ["slack", "linear"])
        assert set(f.nodes()) == {"s1", "s2", "l1"}

    def test_no_match(self):
        G = self._annotated_graph()
        f = filter_by_origin(G, ["wiki"])
        assert f.number_of_nodes() == 0

    def test_all_match(self):
        G = self._annotated_graph()
        f = filter_by_origin(G, ["slack", "linear", "notion"])
        assert f.number_of_nodes() == 4
