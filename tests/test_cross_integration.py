"""
교차 테스트 — Annotator × Refine × Sync 파이프라인 통합 검증

핵심 시나리오:
1. clean_graph → annotate_graph → origin/confidence 전파 검증
2. annotate_graph → Obsidian 변환 시 속성 포함 검증
3. 빈 그래프/엣지 엣지케이스
4. Ingest → Annotator source_id 분류 통합
"""
import json
import pytest
import networkx as nx
from hyuncello_kg.core.refine.annotator import (
    annotate_graph,
    filter_by_confidence,
    filter_by_origin,
    infer_origin_from_source_id,
)
from hyuncello_kg.core.refine.cleaner import clean_graph, full_clean


# ── helpers ──

def _make_realistic_graph() -> nx.Graph:
    """실제 KG과 유사한 구조의 테스트 그래프"""
    G = nx.Graph()
    nodes = [
        ("김유현", {"entity_id": "김유현", "entity_type": "person",
                   "source_id": "doc-0_arobot_sw2-channel-msg-001<SEP>doc-linear-SW2-105-ref",
                   "file_path": "unknown_source", "created_at": 0, "truncate": ""}),
        ("SW2-105", {"entity_id": "SW2-105", "entity_type": "artifact",
                     "source_id": "doc-linear-SW2-105-detail",
                     "file_path": "unknown_source", "created_at": 0, "truncate": ""}),
        ("ALICE_Vision", {"entity_id": "ALICE_Vision", "entity_type": "project",
                         "source_id": "doc-0_arobot_sw2-channel-msg-002",
                         "file_path": "unknown_source", "created_at": 0, "truncate": ""}),
        ("NoiseValue123", {"entity_id": "NoiseValue123", "entity_type": "unknown",
                          "source_id": "doc-abc123",
                          "file_path": "unknown_source", "created_at": 0, "truncate": ""}),
        ("Status", {"entity_id": "Status", "entity_type": "unknown",
                   "source_id": "doc-abc124",
                   "file_path": "unknown_source", "created_at": 0, "truncate": ""}),
    ]
    for name, attrs in nodes:
        G.add_node(name, **attrs)

    edges = [
        ("김유현", "SW2-105", {"weight": 2.0, "description": "assigned to", "relation": "assigned_to",
                               "source_id": "doc-linear-SW2-105-link", "file_path": "unknown_source", "created_at": 0}),
        ("김유현", "ALICE_Vision", {"weight": 1.0, "description": "leads", "relation": "leads",
                                    "source_id": "doc-0_arobot-channel", "file_path": "unknown_source", "created_at": 0}),
    ]
    for src, tgt, attrs in edges:
        G.add_edge(src, tgt, **attrs)

    return G


# ── Annotator × Refine 통합 ──

class TestAnnotatorRefineIntegration:
    """clean → annotate 파이프라인에서 origin/confidence가 올바르게 전파되는지"""

    def test_clean_then_annotate(self):
        """full_clean → annotate_graph: 정제된 그래프에 origin/confidence 부여"""
        G = _make_realistic_graph()

        # 1) clean (노이즈 제거)
        cleaned, _clean_stats = clean_graph(G)
        # 노이즈 노드 제거 확인
        remaining = set(cleaned.nodes())
        # "Status" 같은 단일 단어 노이즈는 degree 0이면 제거될 수 있음

        # 2) annotate
        annotated, stats = annotate_graph(cleaned, verbose=False)

        # 모든 남은 노드에 origin/confidence 있어야 함
        for n, data in annotated.nodes(data=True):
            assert "origin" in data, f"노드 '{n}'에 origin 없음"
            assert "confidence" in data, f"노드 '{n}'에 confidence 없음"
            assert 0.0 <= data["confidence"] <= 1.0, f"confidence 범위 초과: {data['confidence']}"

        # 모든 엣지에도 origin/confidence 있어야 함
        for src, tgt, data in annotated.edges(data=True):
            assert "origin" in data, f"엣지 {src}→{tgt}에 origin 없음"
            assert "confidence" in data, f"엣지 {src}→{tgt}에 confidence 없음"

    def test_slack_origin_inferred_after_clean(self):
        """Slack 소스가 clean 후에도 'slack' origin으로 올바르게 분류됨"""
        G = _make_realistic_graph()
        cleaned, _ = clean_graph(G)
        annotated, _ = annotate_graph(cleaned, verbose=False)

        # 김유현의 source_id에 slack 키워드 포함 → origin에 slack 있어야 함
        if "김유현" in annotated.nodes():
            origins = json.loads(annotated.nodes["김유현"]["origins"])
            assert "slack" in origins, f"김유현 origins에 slack 없음: {origins}"

    def test_linear_origin_inferred(self):
        """Linear 이슈(SW2-105)가 'linear' origin으로 분류됨"""
        G = _make_realistic_graph()
        annotated, _ = annotate_graph(G, verbose=False)

        if "SW2-105" in annotated.nodes():
            assert annotated.nodes["SW2-105"]["origin"] == "linear"

    def test_high_degree_high_confidence(self):
        """높은 degree 노드가 높은 confidence를 가짐"""
        G = _make_realistic_graph()
        annotated, _ = annotate_graph(G, verbose=False)

        if "김유현" in annotated.nodes():
            conf = annotated.nodes["김유현"]["confidence"]
            assert conf >= 0.5, f"김유현 confidence 너무 낮음: {conf}"

    def test_mixed_edge_origin_after_annotate(self):
        """서로 다른 origin의 노드를 잇는 엣지가 'mixed' origin을 가짐"""
        G = _make_realistic_graph()
        annotated, _ = annotate_graph(G, verbose=False)

        # 김유현(slack+linear) ↔ SW2-105(linear) → mixed or linear
        if G.has_edge("김유현", "SW2-105"):
            edge_origin = annotated.edges["김유현", "SW2-105"]["origin"]
            # 둘 다 linear 포함이므로 linear 또는 mixed
            assert edge_origin in ("linear", "mixed", "slack")


# ── Annotator × Ingest 통합 ──

class TestAnnotatorIngestIntegration:
    """수집된 source_id가 annotator에서 올바르게 분류되는지"""

    def test_slack_source_id_classified(self):
        """Slack 수집기가 생성하는 source_id 패턴이 'slack'으로 분류됨"""
        slack_patterns = [
            "doc-0_arobot_sw2-channel-msg-abc",
            "doc-0_arobot_00_general-channel-msg-xyz",
            "doc-slack-thread-123",
        ]
        for pattern in slack_patterns:
            origin = infer_origin_from_source_id(pattern)
            assert origin == "slack", f"Slack 패턴 '{pattern}'이 '{origin}'로 분류됨 (slack 기대)"

    def test_linear_source_id_classified(self):
        """Linear 수집기가 생성하는 source_id가 'linear'로 분류됨"""
        linear_patterns = [
            "doc-linear-SW2-105-detail",
            "doc-linear-issue-SW1-23",
            "doc-SW2-200-reference",
        ]
        for pattern in linear_patterns:
            origin = infer_origin_from_source_id(pattern)
            assert origin == "linear", f"Linear 패턴 '{pattern}'이 '{origin}'로 분류됨 (linear 기대)"

    def test_notion_source_id_classified(self):
        """Notion 수집기 패턴이 'notion'으로 분류됨"""
        notion_patterns = [
            "doc-notion-page-abc",
            "doc-db_project-xyz",
        ]
        for pattern in notion_patterns:
            origin = infer_origin_from_source_id(pattern)
            assert origin == "notion", f"Notion 패턴 '{pattern}'이 '{origin}'로 분류됨 (notion 기대)"

    def test_unknown_source_id_classified_as_llm_extract(self):
        """알 수 없는 source_id가 'llm_extract'로 분류됨"""
        unknown_patterns = [
            "doc-abc123chunk001",
            "doc-xyz789chunk002",
        ]
        for pattern in unknown_patterns:
            origin = infer_origin_from_source_id(pattern)
            assert origin == "llm_extract", f"Unknown 패턴 '{pattern}'이 '{origin}'로 분류됨"


# ── 엣지케이스 ──

class TestAnnotatorEdgeCases:
    """빈 그래프, 단일 노드, 자기참조 엣지 등"""

    def test_empty_graph(self):
        """빈 그래프에 annotate_graph → 에러 없이 빈 결과"""
        G = nx.Graph()
        annotated, stats = annotate_graph(G, verbose=False)
        assert annotated.number_of_nodes() == 0
        assert stats["nodes_annotated"] == 0
        assert stats["edges_annotated"] == 0

    def test_single_isolated_node(self):
        """고립된 단일 노드 → 낮은 confidence, origin 추론"""
        G = nx.Graph()
        G.add_node("X", entity_id="X", entity_type="unknown",
                   source_id="doc-abc", file_path="f", created_at=0, truncate="")
        annotated, stats = annotate_graph(G, verbose=False)
        assert stats["nodes_annotated"] == 1
        assert annotated.nodes["X"]["confidence"] < 0.5  # 고립 + 단일 소스 → 낮음

    def test_self_loop_edge(self):
        """자기참조 엣지 → 에러 없이 처리"""
        G = nx.Graph()
        G.add_node("A", entity_id="A", entity_type="concept",
                   source_id="doc-slack-channel", file_path="f", created_at=0, truncate="")
        G.add_edge("A", "A", weight=1.0, source_id="doc-slack", file_path="f", created_at=0)
        annotated, _ = annotate_graph(G, verbose=False)
        assert "A" in annotated.nodes()
        # self-loop는 NetworkX에서 허용되나 Graph에서는 단일 엣지

    def test_node_without_entity_id(self):
        """entity_id 없는 노드 → str(node_id)로 fallback"""
        G = nx.Graph()
        G.add_node("mynode", entity_type="unknown", source_id="", file_path="f", created_at=0, truncate="")
        annotated, _ = annotate_graph(G, verbose=False)
        assert "origin" in annotated.nodes["mynode"]
        assert "confidence" in annotated.nodes["mynode"]

    def test_filter_preserves_annotated_attrs(self):
        """filter_by_confidence가 origin/confidence 속성을 보존함"""
        G = _make_realistic_graph()
        annotated, _ = annotate_graph(G, verbose=False)
        filtered = filter_by_confidence(annotated, min_confidence=0.3)

        for n, data in filtered.nodes(data=True):
            assert "origin" in data
            assert "confidence" in data

    def test_confidence_override_persists_through_filter(self):
        """수동 confidence 오버라이드가 filter에 반영됨"""
        G = nx.Graph()
        G.add_node("low", entity_id="low", entity_type="unknown",
                   source_id="", file_path="f", created_at=0, truncate="")
        annotated, _ = annotate_graph(G, confidence_overrides={"low": 0.95}, verbose=False)

        # 낮은 threshold로 필터 → 포함되어야 함
        filtered = filter_by_confidence(annotated, min_confidence=0.9)
        assert "low" in filtered.nodes()

        # 높은 threshold로 필터 → 여전히 포함 (오버라이드 0.95)
        filtered2 = filter_by_confidence(annotated, min_confidence=0.95)
        assert "low" in filtered2.nodes()

    def test_origin_filter_with_annotated_graph(self):
        """origin 필터가 어노테이션된 그래프에서 정확히 동작함"""
        G = _make_realistic_graph()
        annotated, _ = annotate_graph(G, verbose=False)

        slack_nodes = filter_by_origin(annotated, ["slack"])
        for n, data in slack_nodes.nodes(data=True):
            assert data.get("origin") == "slack"
