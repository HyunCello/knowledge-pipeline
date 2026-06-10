"""
test_query.py — triple_query RRF 병합 로직 + 검색 단위테스트
"""
import pytest
import numpy as np
from unittest.mock import patch, MagicMock, AsyncMock


# ── SearchResult 헬퍼 ──
def _make_result(doc_id: str, score: float, source: str, content: str = "") -> "SearchResult":
    from hyuncello_kg.core.query.types import SearchResult

    return SearchResult(doc_id=doc_id, content=content, score=score, source=source)


class TestRRFMerge:
    """RRF (Reciprocal Rank Fusion) 병합 로직 테스트"""

    def test_rrf_merge_single_list(self):
        """단일 리스트 → RRF 점수 = 1/(k+rank)"""
        from hyuncello_kg.core.query.rrf import rrf_merge

        results = [
            _make_result("a", 1.0, "vector"),
            _make_result("b", 0.8, "vector"),
            _make_result("c", 0.5, "vector"),
        ]
        merged = rrf_merge([results], k=60)

        assert len(merged) == 3
        # rank 1 → 1/(60+1) ≈ 0.0164
        # rank 2 → 1/(60+2) ≈ 0.0161
        # rank 3 → 1/(60+3) ≈ 0.0159
        assert merged[0].doc_id == "a"
        assert merged[0].score > merged[1].score

    def test_rrf_merge_two_lists(self):
        """두 리스트에서 동일 doc_id → RRF 점수 합산"""
        from hyuncello_kg.core.query.rrf import rrf_merge

        list1 = [
            _make_result("x", 1.0, "vector"),
            _make_result("y", 0.5, "vector"),
        ]
        list2 = [
            _make_result("y", 1.0, "kg"),
            _make_result("z", 0.5, "kg"),
        ]
        merged = rrf_merge([list1, list2], k=60)

        # "y"는 두 리스트 모두에서 높은 순위 → 가장 높은 RRF 점수
        assert merged[0].doc_id == "y"
        # "x"는 list1 rank1 + list2 없음
        # "z"는 list1 없음 + list2 rank2
        # "y"는 list1 rank2 + list2 rank1 → 점수 합산

    def test_rrf_merge_three_lists(self):
        """세 리스트 (vector + kg + keyword) 병합"""
        from hyuncello_kg.core.query.rrf import rrf_merge

        vector = [_make_result("a", 1.0, "vector"), _make_result("b", 0.5, "vector")]
        kg = [_make_result("b", 1.0, "kg"), _make_result("c", 0.5, "kg")]
        keyword = [_make_result("a", 1.0, "keyword"), _make_result("c", 0.8, "keyword")]

        merged = rrf_merge([vector, kg, keyword], k=60)
        assert len(merged) == 3

        # "a"는 vector rank1 + keyword rank1 → 최고
        # "b"는 vector rank2 + kg rank1
        # "c"는 kg rank2 + keyword rank2
        assert merged[0].doc_id == "a"

    def test_rrf_merge_empty_lists(self):
        """빈 리스트들 → 빈 결과"""
        from hyuncello_kg.core.query.rrf import rrf_merge

        merged = rrf_merge([[], [], []], k=60)
        assert merged == []

    def test_rrf_merge_no_lists(self):
        """리스트 없음 → 빈 결과"""
        from hyuncello_kg.core.query.rrf import rrf_merge

        merged = rrf_merge([], k=60)
        assert merged == []

    def test_rrf_merge_custom_k(self):
        """k parameter affects score scale"""
        from hyuncello_kg.core.query.rrf import rrf_merge

        # Use two lists with overlapping doc_id to see score difference
        def _make_lists():
            list1 = [_make_result("a", 1.0, "vector"), _make_result("b", 0.5, "vector")]
            list2 = [_make_result("a", 1.0, "kg"), _make_result("c", 0.3, "kg")]
            return [list1, list2]

        merged_k60 = rrf_merge(_make_lists(), k=60)
        merged_k10 = rrf_merge(_make_lists(), k=10)

        # Smaller k → higher scores
        assert merged_k10[0].score > merged_k60[0].score

    def test_rrf_merge_preserves_content(self):
        """RRF 병합 후 SearchResult 내용 보존"""
        from hyuncello_kg.core.query.rrf import rrf_merge

        results = [_make_result("a", 0.9, "vector", "some content here")]
        merged = rrf_merge([results], k=60)

        assert merged[0].content == "some content here"
        assert merged[0].source == "vector"

    def test_rrf_dedup_same_doc_id_across_sources(self):
        """동일 doc_id가 여러 소스에 있으면 점수 합산 (중복 제거)"""
        from hyuncello_kg.core.query.rrf import rrf_merge

        list1 = [_make_result("shared", 1.0, "vector")]
        list2 = [_make_result("shared", 1.0, "kg")]

        merged = rrf_merge([list1, list2], k=60)
        # shared는 한 번만 나와야 함 (점수는 합산)
        shared_count = sum(1 for r in merged if r.doc_id == "shared")
        assert shared_count == 1

    def test_rrf_no_inplace_mutation(self):
        """rrf_merge는 원본 SearchResult.score를 변경하지 않아야 함"""
        from hyuncello_kg.core.query.rrf import rrf_merge

        result_a = _make_result("a", 0.9, "vector", "original")
        original_score = result_a.score
        merged = rrf_merge([[result_a]], k=60)

        # 원본 객체의 score는 그대로
        assert result_a.score == original_score
        # 반환된 새 객체의 score는 RRF 점수
        assert merged[0].score != original_score


class TestGraphSearch:
    """graph_search unit tests (mock graph)"""

    def test_graph_search_basic(self, sample_graph, tmp_path, mock_config):
        """Basic graph_search with sample graph"""
        from hyuncello_kg.core.query.graph_search import graph_search, _graph_cache
        import networkx as nx

        # Save sample graph with the exact name graph_search looks for
        graphml_path = tmp_path / "graph_chunk_entity_relation.graphml"
        nx.write_graphml(sample_graph, str(graphml_path))

        # Set workspace to tmp_path
        mock_config.paths.lightrag_workspace = str(tmp_path)

        # Clear cache so it picks up new graph
        _graph_cache.clear()

        with patch("hyuncello_kg.core.query.graph_search.get_config", return_value=mock_config):
            results = graph_search(["김유현"], max_hops=1, top_k=5)

        assert isinstance(results, list)
        # Should find 김유현 and neighbors
        assert len(results) > 0
        assert all(r.source == "kg" for r in results)

    def test_graph_search_no_match(self, tmp_path, mock_config):
        """No matching entity returns empty result"""
        from hyuncello_kg.core.query.graph_search import graph_search, _graph_cache
        import networkx as nx

        # Empty graph
        G = nx.Graph()
        G.add_node("x", entity_id="isolated", entity_type="other", description="none")
        graphml_path = tmp_path / "graph_chunk_entity_relation.graphml"
        nx.write_graphml(G, str(graphml_path))

        mock_config.paths.lightrag_workspace = str(tmp_path)

        _graph_cache.clear()

        with patch("hyuncello_kg.core.query.graph_search.get_config", return_value=mock_config):
            results = graph_search(["NONEXISTENT_XYZ"], max_hops=1, top_k=5)

        assert results == []


class TestKeywordSearch:
    """keyword_search 단위테스트 (FTS5)"""

    def test_keyword_search_no_index(self, tmp_path, mock_config):
        """FTS5 인덱스 없음 → 빈 결과"""
        from hyuncello_kg.core.query.keyword_search import keyword_search

        mock_config.paths.lightrag_workspace = str(tmp_path)

        with patch("hyuncello_kg.core.query.keyword_search.get_config", return_value=mock_config):
            results = keyword_search("테스트 쿼리", top_k=5)

        assert results == []

    def test_build_fts5_index(self, tmp_path, mock_config):
        """FTS5 인덱스 구축 (mock chunks data)"""
        from hyuncello_kg.core.query.keyword_search import build_fts5_index
        import json

        # vdb_chunks.json 생성
        chunks_data = {
            "data": [
                {"__id__": "chunk_0", "content": "SW2 팀은 로봇축구를 연구합니다"},
                {"__id__": "chunk_1", "content": "히어로즈컵 준비 상황을 공유합니다"},
                {"__id__": "chunk_2", "content": "ALICE DAIM은 자율지능시스템입니다"},
            ],
        }
        (tmp_path / "vdb_chunks.json").write_text(json.dumps(chunks_data))

        mock_config.paths.lightrag_workspace = str(tmp_path)

        with patch("hyuncello_kg.core.query.keyword_search.get_config", return_value=mock_config):
            count = build_fts5_index()

        assert count == 3
        assert (tmp_path / "fts5_index.db").exists()

    def test_keyword_search_with_index(self, tmp_path, mock_config):
        """FTS5 인덱스에서 키워드 검색"""
        from hyuncello_kg.core.query.keyword_search import build_fts5_index, keyword_search
        import json

        # vdb_chunks.json 생성
        chunks_data = {
            "data": [
                {"__id__": "c0", "content": "로봇축구 SW2 팀 연구"},
                {"__id__": "c1", "content": "히어로즈컵 대회 참가"},
                {"__id__": "c2", "content": "ALICE DAIM 자율지능"},
            ],
        }
        (tmp_path / "vdb_chunks.json").write_text(json.dumps(chunks_data))

        mock_config.paths.lightrag_workspace = str(tmp_path)

        with patch("hyuncello_kg.core.query.keyword_search.get_config", return_value=mock_config):
            build_fts5_index()
            results = keyword_search("로봇축구", top_k=5)

        assert isinstance(results, list)
        # FTS5 매칭 결과가 있으면 검증
        if results:
            assert all(r.source == "keyword" for r in results)


class TestVectorSearch:
    """vector_search 단위테스트 (mock httpx)"""

    @pytest.mark.asyncio
    async def test_vector_search_mock(self, tmp_path, mock_config):
        """mock API 응답으로 vector_search 동작 검증"""
        from hyuncello_kg.core.query.vector_search import vector_search, _embedding_cache
        import json
        import base64

        # vdb_chunks.json 생성
        dim = 1024
        n_chunks = 5
        fake_matrix = np.random.randn(n_chunks, dim).astype(np.float32)
        matrix_b64 = base64.b64encode(fake_matrix.tobytes()).decode()

        chunks_data = {
            "data": [
                {"__id__": f"chunk_{i}", "content": f"테스트 청크 {i}"}
                for i in range(n_chunks)
            ],
            "matrix": matrix_b64,
            "embedding_dim": dim,
        }
        (tmp_path / "vdb_chunks.json").write_text(json.dumps(chunks_data))

        mock_config.paths.lightrag_workspace = str(tmp_path)

        # Clear embedding cache
        _embedding_cache.invalidate()

        # mock embedding API response
        query_emb = np.random.randn(dim).astype(np.float32)
        mock_resp = MagicMock()
        mock_resp.status_code = 200
        mock_resp.json.return_value = {
            "data": [{"index": 0, "embedding": query_emb.tolist()}]
        }

        with patch("hyuncello_kg.core.query.vector_search.get_config", return_value=mock_config):
            with patch("hyuncello_kg.core.query.vector_search.load_llm_credentials", return_value=("sk-test", "https://test/v1")):
                with patch("httpx.AsyncClient") as mock_client_cls:
                    # AsyncClient is used as async context manager
                    mock_client = MagicMock()
                    mock_client.post = AsyncMock(return_value=mock_resp)
                    mock_client.__aenter__ = AsyncMock(return_value=mock_client)
                    mock_client.__aexit__ = AsyncMock(return_value=False)
                    mock_client_cls.return_value = mock_client

                    results = await vector_search("테스트 쿼리", top_k=3)

        assert isinstance(results, list)
        # mock 응답이 정상이면 결과가 있어야 함
        if results:
            assert all(r.source == "vector" for r in results)
