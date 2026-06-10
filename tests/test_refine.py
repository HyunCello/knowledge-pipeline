"""
test_refine.py — graph loader, cleaner, stats (샘플 GraphML로)
"""
import pytest
import networkx as nx
from pathlib import Path
from unittest.mock import patch


class TestGraphLoader:
    """hyuncello_kg.core.refine.loader 모듈 테스트"""

    def test_load_graph_from_path(self, sample_graphml):
        """지정된 경로에서 GraphML 로드"""
        from hyuncello_kg.core.refine.loader import load_graph

        G = load_graph(str(sample_graphml))
        assert G.number_of_nodes() > 0
        assert G.number_of_edges() > 0

    def test_load_graph_file_not_found(self, tmp_path):
        """존재하지 않는 경로 → FileNotFoundError"""
        from hyuncello_kg.core.refine.loader import load_graph

        with pytest.raises(FileNotFoundError):
            load_graph(str(tmp_path / "nonexistent.graphml"))

    def test_save_graph(self, sample_graph, tmp_path):
        """GraphML 저장 후 재로드 → 동일 그래프"""
        from hyuncello_kg.core.refine.loader import save_graph

        out_path = tmp_path / "saved.graphml"
        save_graph(sample_graph, str(out_path))

        assert out_path.exists()
        G2 = nx.read_graphml(str(out_path))
        assert G2.number_of_nodes() == sample_graph.number_of_nodes()
        assert G2.number_of_edges() == sample_graph.number_of_edges()

    def test_get_degree_map(self, sample_graph):
        """노드 ID → degree 매핑"""
        from hyuncello_kg.core.refine.loader import get_degree_map

        deg_map = get_degree_map(sample_graph)
        assert isinstance(deg_map, dict)
        # 샘플 그래프의 노드가 모두 포함
        assert len(deg_map) == sample_graph.number_of_nodes()
        # degree는 0 이상
        for node_id, deg in deg_map.items():
            assert deg >= 0

    def test_filter_by_degree(self, sample_graph):
        """degree >= min_degree subgraph filter"""
        from hyuncello_kg.core.refine.loader import filter_by_degree

        core = filter_by_degree(sample_graph, min_degree=3)
        assert isinstance(core, nx.Graph)
        assert core.number_of_nodes() < sample_graph.number_of_nodes()
        # All nodes in the subgraph should have degree >= 3 IN THE ORIGINAL graph
        # (subgraph degree may be lower due to missing edges)
        for n in core.nodes():
            assert sample_graph.degree(n) >= 3

    def test_filter_by_degree_high_threshold(self, sample_graph):
        """min_degree가 너무 높으면 빈 그래프"""
        from hyuncello_kg.core.refine.loader import filter_by_degree

        core = filter_by_degree(sample_graph, min_degree=100)
        assert core.number_of_nodes() == 0

    def test_get_node(self, sample_graph):
        """이름으로 노드 속성 조회"""
        from hyuncello_kg.core.refine.loader import get_node

        node_data = get_node(sample_graph, "김유현")
        assert node_data is not None
        assert node_data.get("entity_type") == "person"

    def test_get_node_not_found(self, sample_graph):
        """존재하지 않는 노드 → None"""
        from hyuncello_kg.core.refine.loader import get_node

        assert get_node(sample_graph, "NONEXISTENT_ENTITY") is None

    def test_get_neighbors(self, sample_graph):
        """N-hop 이웃 노드 조회"""
        from hyuncello_kg.core.refine.loader import get_neighbors

        neighbors = get_neighbors(sample_graph, "김유현", hops=1)
        assert isinstance(neighbors, set)
        # 김유현은 여러 노드와 연결됨
        assert len(neighbors) > 0

    def test_get_neighbors_2_hops(self, sample_graph):
        """2-hop 이웃이 1-hop보다 많음"""
        from hyuncello_kg.core.refine.loader import get_neighbors

        hop1 = get_neighbors(sample_graph, "김유현", hops=1)
        hop2 = get_neighbors(sample_graph, "김유현", hops=2)
        assert len(hop2) >= len(hop1)


class TestCleaner:
    """hyuncello_kg.core.refine.cleaner 모듈 테스트"""

    def test_detect_noise_filename(self):
        """파일명 노이즈 감지"""
        from hyuncello_kg.core.refine.cleaner import detect_noise

        assert detect_noise("config.yaml") == "filename"
        assert detect_noise("main.py") == "filename"
        assert detect_noise("README.md") == "filename"

    def test_detect_noise_status_value(self):
        """상태값 노이즈 감지"""
        from hyuncello_kg.core.refine.cleaner import detect_noise

        assert detect_noise("true") == "status_value"
        assert detect_noise("false") == "status_value"
        assert detect_noise("null") == "status_value"

    def test_detect_noise_pure_number(self):
        """순수 숫자 노이즈 감지"""
        from hyuncello_kg.core.refine.cleaner import detect_noise

        assert detect_noise("42") == "pure_number"
        assert detect_noise("3.14") == "pure_number"

    def test_detect_noise_short_hex(self):
        """short hex 노이즈 감지"""
        from hyuncello_kg.core.refine.cleaner import detect_noise

        assert detect_noise("0x1a2b") == "short_hex"

    def test_detect_noise_clean(self):
        """정상 엔티티명 → None"""
        from hyuncello_kg.core.refine.cleaner import detect_noise

        assert detect_noise("김유현") is None
        assert detect_noise("AROBOT") is None
        assert detect_noise("히어로즈컵") is None

    def test_detect_noise_empty(self):
        """빈 문자열 / 짧은 이름 → empty"""
        from hyuncello_kg.core.refine.cleaner import detect_noise

        assert detect_noise("") == "empty"
        assert detect_noise(" ") == "empty"
        assert detect_noise("a") == "empty"

    def test_clean_graph_removes_noise(self, sample_graph):
        """clean_graph: 노이즈 노드 제거"""
        from hyuncello_kg.core.refine.cleaner import clean_graph

        G = sample_graph.copy()
        original_nodes = G.number_of_nodes()
        cleaned, stats = clean_graph(G, verbose=False)

        assert stats["noise_removed"] > 0
        assert cleaned.number_of_nodes() < original_nodes

    def test_clean_graph_merges_case_insensitive_duplicates(self):
        """clean_graph: 소문자 기준 중복 병합"""
        from hyuncello_kg.core.refine.cleaner import clean_graph

        G = nx.Graph()
        G.add_node("a", entity_id="SW2", entity_type="organization", description="SW2 팀")
        G.add_node("b", entity_id="sw2", entity_type="organization", description="sw2 팀")
        G.add_edge("a", "b", relation="duplicate")

        cleaned, stats = clean_graph(G, verbose=False)
        assert stats["merged_groups"] >= 1
        assert stats["merged_nodes"] >= 1
        # 같은 소문자 → 1개로 병합
        assert cleaned.number_of_nodes() == 1

    def test_semantic_merge(self):
        """semantic_merge: merge variant entity names"""
        from hyuncello_kg.core.refine.cleaner import semantic_merge

        # Build a clean graph (no noise, no case-dupes) to test semantic merge alone
        G = nx.Graph()
        G.add_node("a", entity_id="김유현", entity_type="person", description="소장")
        G.add_node("b", entity_id="Kim Yuhyeon", entity_type="person", description="영문명")
        G.add_node("c", entity_id="AROBOT", entity_type="organization", description="회사")
        G.add_edge("a", "c", relation="소속")
        G.add_edge("b", "c", relation="소속")

        original_nodes = G.number_of_nodes()
        merged, stats = semantic_merge(G, verbose=False)
        # 김유현 and Kim Yuhyeon should be merged (1 node reduction)
        assert stats["merged_nodes"] >= 1
        assert merged.number_of_nodes() < original_nodes

    def test_semantic_merge_custom_map(self):
        """semantic_merge: 커스텀 병합 맵"""
        from hyuncello_kg.core.refine.cleaner import semantic_merge

        G = nx.Graph()
        G.add_node("a", entity_id="TeamA", entity_type="organization")
        G.add_node("b", entity_id="team-a", entity_type="organization")
        G.add_edge("a", "b", relation="related")

        custom_map = {"TeamA": ["team-a"]}
        merged, stats = semantic_merge(G, merge_map=custom_map, verbose=False)
        assert stats["merged_nodes"] >= 1

    def test_full_clean_pipeline(self, sample_graph):
        """full_clean: 전체 파이프라인 (1차 + 2차)"""
        from hyuncello_kg.core.refine.cleaner import full_clean

        G = sample_graph.copy()
        cleaned, stats = full_clean(G, verbose=False)

        assert "noise_removed" in stats
        assert "dedup_merged" in stats
        assert "final_nodes" in stats
        assert "final_edges" in stats
        assert stats["final_nodes"] < sample_graph.number_of_nodes()

    def test_full_clean_with_output(self, sample_graph, tmp_path):
        """full_clean + GraphML 저장"""
        from hyuncello_kg.core.refine.cleaner import full_clean

        G = sample_graph.copy()
        out_path = tmp_path / "cleaned.graphml"
        cleaned, stats = full_clean(G, output_path=str(out_path), verbose=False)

        assert out_path.exists()


class TestStats:
    """hyuncello_kg.core.refine.stats 모듈 테스트"""

    def test_degree_distribution(self, sample_graph):
        """degree 분포 통계"""
        from hyuncello_kg.core.refine.stats import degree_distribution

        stats = degree_distribution(sample_graph)

        assert stats["total_nodes"] == sample_graph.number_of_nodes()
        assert stats["total_edges"] == sample_graph.number_of_edges()
        assert "min_degree" in stats
        assert "max_degree" in stats
        assert "mean_degree" in stats
        assert stats["mean_degree"] >= 0

    def test_degree_distribution_cumulative(self, sample_graph):
        """degree 누적 통계"""
        from hyuncello_kg.core.refine.stats import degree_distribution

        stats = degree_distribution(sample_graph)
        cum = stats["cumulative"]

        assert "deg_0" in cum
        assert "deg_ge_3" in cum
        assert "deg_ge_10" in cum

    def test_degree_distribution_empty_graph(self):
        """빈 그래프 → 안전한 기본값"""
        from hyuncello_kg.core.refine.stats import degree_distribution

        G = nx.Graph()
        stats = degree_distribution(G)

        assert stats["total_nodes"] == 0
        assert stats["min_degree"] == 0
        assert stats["max_degree"] == 0
        assert stats["mean_degree"] == 0

    def test_type_distribution(self, sample_graph):
        """entity_type별 통계"""
        from hyuncello_kg.core.refine.stats import type_distribution

        stats = type_distribution(sample_graph)

        assert isinstance(stats, dict)
        assert "person" in stats
        assert "organization" in stats
        assert stats["person"]["count"] > 0
        assert stats["person"]["avg_degree"] >= 0
        assert len(stats["person"]["top_5"]) > 0

    def test_type_distribution_top5_sorted(self, sample_graph):
        """top_5가 degree 내림차순 정렬"""
        from hyuncello_kg.core.refine.stats import type_distribution

        stats = type_distribution(sample_graph)
        for etype, info in stats.items():
            degs = [d for _, d in info["top_5"]]
            assert degs == sorted(degs, reverse=True)
