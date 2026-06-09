"""
test_index.py — index 모듈 리팩토링 테스트
- 하드코딩 제거 확인
- common 모듈 통합 확인
- 함수 분리 확인 (run_full_index, run_split_index, run_split_books)
- split_books 로직 테스트
"""
import os
import pytest
import numpy as np
from pathlib import Path
from unittest.mock import patch, MagicMock, AsyncMock


# ── common.llm 테스트 ──


class TestLlmModule:
    """hyuncello_kg.common.llm module tests (no real API calls)"""

    def test_get_llm_credentials_from_config(self, mock_config, mock_api_key_env):
        """get_llm_credentials returns (api_key, api_base) from config"""
        from hyuncello_kg.common.llm import get_llm_credentials
        from hyuncello_kg.common.config import get_config
        import hyuncello_kg.common.config as config_mod

        # 설정된 mock_config를 사용하도록 싱글톤 교체
        old = config_mod._config
        config_mod._config = mock_config
        try:
            api_key, api_base = get_llm_credentials()
            assert api_key is not None
            assert "llm.arobot4all.dev" in api_base or "v1" in api_base
        finally:
            config_mod._config = old

    def test_get_llm_credentials_missing_key_raises(self, mock_config, monkeypatch):
        """get_llm_credentials raises RuntimeError when no key found"""
        from hyuncello_kg.common.llm import get_llm_credentials
        import hyuncello_kg.common.config as config_mod

        # 모든 키 소스 제거
        monkeypatch.delenv("OPENAI_API_KEY", raising=False)
        monkeypatch.delenv("GLM_API_KEY", raising=False)
        monkeypatch.delenv("AROBOT_API_KEY", raising=False)

        empty_config = MagicMock()
        empty_config.models.api_base = "https://test/v1"
        old = config_mod._config
        config_mod._config = empty_config
        try:
            # llm 모듈이 import한 바인딩을 패치해야 함 (from .api import load_llm_credentials)
            with patch("hyuncello_kg.common.llm.load_llm_credentials", return_value=(None, "https://test/v1")):
                with pytest.raises(RuntimeError, match="API 키"):
                    get_llm_credentials()
        finally:
            config_mod._config = old

    @pytest.mark.asyncio
    async def test_llm_model_func_mock(self, mock_config, monkeypatch):
        """llm_model_func calls API with correct parameters"""
        from hyuncello_kg.common.llm import llm_model_func
        import hyuncello_kg.common.config as config_mod

        old = config_mod._config
        config_mod._config = mock_config
        try:
            mock_resp = MagicMock()
            mock_resp.status_code = 200
            mock_resp.json.return_value = {
                "choices": [{"message": {"content": "test response"}}]
            }

            mock_client = MagicMock()
            mock_client.post.return_value = mock_resp

            with patch("hyuncello_kg.common.llm._get_http_client", return_value=mock_client):
                with patch("hyuncello_kg.common.llm.get_llm_credentials",
                           return_value=("sk-test", "https://test.api/v1")):
                    result = await llm_model_func("hello", system_prompt="you are bot")
                    assert result == "test response"
                    mock_client.post.assert_called_once()
                    call_args = mock_client.post.call_args
                    assert "chat/completions" in call_args[0][0]
        finally:
            config_mod._config = old

    @pytest.mark.asyncio
    async def test_embedding_func_mock(self, mock_config):
        """embedding_func returns numpy array with correct shape"""
        from hyuncello_kg.common.llm import embedding_func
        import hyuncello_kg.common.config as config_mod

        old = config_mod._config
        config_mod._config = mock_config
        try:
            mock_embedding = [0.1] * 1024
            mock_resp = MagicMock()
            mock_resp.status_code = 200
            mock_resp.json.return_value = {
                "data": [{"index": 0, "embedding": mock_embedding}]
            }

            mock_client = MagicMock()
            mock_client.post.return_value = mock_resp

            with patch("hyuncello_kg.common.llm._get_http_client", return_value=mock_client):
                with patch("hyuncello_kg.common.llm.get_llm_credentials",
                           return_value=("sk-test", "https://test.api/v1")):
                    result = await embedding_func(["test text"])
                    assert result.shape == (1, 1024)
                    assert result.dtype == np.float32
        finally:
            config_mod._config = old

    def test_make_embedding_func(self, mock_config):
        """make_embedding_func creates EmbeddingFunc with correct dim"""
        from hyuncello_kg.common.llm import make_embedding_func
        import hyuncello_kg.common.config as config_mod

        old = config_mod._config
        config_mod._config = mock_config
        try:
            with patch("hyuncello_kg.common.llm.get_config", return_value=mock_config):
                emb_func = make_embedding_func(embed_dim=768)
                assert emb_func.embedding_dim == 768
        finally:
            config_mod._config = old


# ── split_books 테스트 ──


class TestSplitBooks:
    """split_books.py 로직 테스트"""

    def test_split_book_basic(self, tmp_path):
        """split_book creates chapter files from book content"""
        from hyuncello_kg.index.split_books import split_book

        # 실제 구분자 패턴에 맞는 테스트 데이터 생성
        # 패턴: \n={10,}\n[(\d{2}(?:-\d{1,2})?)]\n={10,}
        content = "Book Title\n\nIntro text here\n\n"
        content += "=" * 12 + "\n"
        content += "[01]\n"
        content += "=" * 12 + "\n"
        content += "\nChapter 1 content here with enough text to make it meaningful.\n\n"
        content += "=" * 12 + "\n"
        content += "[02]\n"
        content += "=" * 12 + "\n"
        content += "\nChapter 2 content here with enough text to make it meaningful as well.\n"

        book_file = tmp_path / "test_book.txt"
        book_file.write_text(content, encoding="utf-8")

        out_dir = str(tmp_path / "split_output")
        files = split_book(str(book_file), out_dir, "testbook")

        assert len(files) >= 1
        # 출력 디렉토리 확인
        assert os.path.isdir(out_dir)

    def test_split_book_nonexistent_file(self, tmp_path):
        """split_book raises for non-existent file"""
        from hyuncello_kg.index.split_books import split_book

        with pytest.raises(FileNotFoundError):
            split_book("/nonexistent/file.txt", str(tmp_path / "out"), "prefix")

    def test_run_split_books_with_missing_file(self, tmp_path):
        """run_split_books skips missing files gracefully"""
        from hyuncello_kg.index.split_books import run_split_books

        files = run_split_books(
            book_files=[("/nonexistent/book1.txt", "book1")],
            out_dir=str(tmp_path / "output"),
        )
        assert files == []

    def test_run_split_books_default_params(self):
        """run_split_books works with default params (no files exist)"""
        from hyuncello_kg.index.split_books import run_split_books

        # 기본 경로에 파일이 없으면 빈 결과
        files = run_split_books(
            book_files=[("/tmp/nonexistent_book_xyz.txt", "nobook")],
            out_dir="/tmp/test_split_output",
        )
        assert files == []


# ── full_index 리팩토링 확인 ──


class TestFullIndexRefactored:
    """full_index.py 리팩토링 검증 (하드코딩 제거, 함수 분리)"""

    def test_no_hardcoded_paths(self):
        """full_index.py에 하드코딩 절대경로가 없는지 확인"""
        import hyuncello_kg.index.full_index as mod
        source = open(mod.__file__).read()

        # 하드코딩 VAULT 경로 확인
        assert '/Users/yuhyun/Library/' not in source
        # 하드코딩 API_BASE 확인
        assert '"https://llm.arobot4all.dev/v1"' not in source
        # 직접 .env 파싱 확인
        assert "with open(os.path.expanduser" not in source
        assert ".env" not in source.replace('"""', '').replace("# .env", "")
        # os.environ 오염 확인
        assert 'os.environ["OPENAI_API_KEY"]' not in source
        assert 'os.environ["OPENAI_BASE_URL"]' not in source

    def test_imports_common_modules(self):
        """full_index.py가 common 모듈을 사용하는지 확인"""
        import hyuncello_kg.index.full_index as mod
        source = open(mod.__file__).read()

        assert "from ..common.config import get_config" in source
        assert "from ..common.llm import" in source

    def test_run_full_index_is_function(self):
        """run_full_index가 함수로 정의되어 있는지 확인"""
        from hyuncello_kg.index.full_index import run_full_index
        assert callable(run_full_index)
        assert asyncio is not None  # async 함수

    def test_run_full_index_accepts_params(self):
        """run_full_index가 매개변수를 받는지 확인"""
        import inspect
        from hyuncello_kg.index.full_index import run_full_index
        sig = inspect.signature(run_full_index)
        params = list(sig.parameters.keys())
        assert "working_dir" in params
        assert "vault_dir" in params


# ── split_index 리팩토링 확인 ──


class TestSplitIndexRefactored:
    """split_index.py 리팩토링 검증"""

    def test_no_hardcoded_paths(self):
        """split_index.py에 하드코딩 절대경로가 없는지 확인"""
        import hyuncello_kg.index.split_index as mod
        source = open(mod.__file__).read()

        # Shebang 확인
        assert not source.startswith("#!/")
        # 하드코딩 API_BASE 확인
        assert '"https://llm.arobot4all.dev/v1"' not in source
        # 직접 .env 파싱 확인
        assert 'with open(os.path.expanduser("~/.hermes/.env"))' not in source
        # os.environ 오염 확인
        assert 'os.environ["OPENAI_API_KEY"]' not in source

    def test_no_shebang(self):
        """split_index.py에 하드코딩 shebang이 없는지 확인"""
        import hyuncello_kg.index.split_index as mod
        source = open(mod.__file__).read()
        assert not source.startswith("#!/Users/")

    def test_imports_common_modules(self):
        """split_index.py가 common 모듈을 사용하는지 확인"""
        import hyuncello_kg.index.split_index as mod
        source = open(mod.__file__).read()

        assert "from ..common.config import get_config" in source
        assert "from ..common.llm import" in source

    def test_run_split_index_is_function(self):
        """run_split_index가 함수로 정의되어 있는지 확인"""
        from hyuncello_kg.index.split_index import run_split_index
        assert callable(run_split_index)

    def test_run_split_index_accepts_params(self):
        """run_split_index가 매개변수를 받는지 확인"""
        import inspect
        from hyuncello_kg.index.split_index import run_split_index
        sig = inspect.signature(run_split_index)
        params = list(sig.parameters.keys())
        assert "working_dir" in params
        assert "split_dir" in params


# ── lightrag_to_obsidian_legacy 삭제 확인 ──


class TestLegacyRemoved:
    """lightrag_to_obsidian_legacy.py 삭제 확인"""

    def test_legacy_file_removed(self):
        """lightrag_to_obsidian_legacy.py가 존재하지 않는지 확인"""
        legacy_path = Path(__file__).parent.parent / "hyuncello_kg" / "index" / "lightrag_to_obsidian_legacy.py"
        assert not legacy_path.exists(), f"Legacy file should be deleted: {legacy_path}"

    def test_sync_module_exists(self):
        """sync/kg_to_obsidian.py에 동일 기능이 존재하는지 확인"""
        sync_path = Path(__file__).parent.parent / "hyuncello_kg" / "sync" / "kg_to_obsidian.py"
        assert sync_path.exists(), f"sync module should exist: {sync_path}"


# ── __init__.py exports 테스트 ──


class TestIndexInit:
    """index/__init__.py exports 테스트"""

    def test_exports_run_functions(self):
        """__init__.py가 run_* 함수를 export하는지 확인"""
        from hyuncello_kg.index import run_full_index, run_split_index, run_split_books
        assert callable(run_full_index)
        assert callable(run_split_index)
        assert callable(run_split_books)

    def test_all_list(self):
        """__all__에 필요한 함수들이 포함되어 있는지 확인"""
        import hyuncello_kg.index
        assert "run_full_index" in hyuncello_kg.index.__all__
        assert "run_split_index" in hyuncello_kg.index.__all__
        assert "run_split_books" in hyuncello_kg.index.__all__


import asyncio
import json
import hashlib
import inspect


# ── slack_index 중복 선필터링 + 배치 병렬화 테스트 ──


class TestSlackIndex:
    """slack_index.py 중복 선필터링 및 배치 병렬화 테스트"""

    def test_compute_content_hash_same_content(self):
        """같은 내용 → 같은 해시"""
        from hyuncello_kg.index.slack_index import _compute_content_hash

        content = "Slack 대화 내용입니다"
        h1 = _compute_content_hash(content)
        h2 = _compute_content_hash(content)
        assert h1 == h2
        # MD5 해시 길이 확인 (32 hex chars)
        assert len(h1) == 32

    def test_compute_content_hash_different_content(self):
        """다른 내용 → 다른 해시"""
        from hyuncello_kg.index.slack_index import _compute_content_hash

        h1 = _compute_content_hash("첫 번째 대화")
        h2 = _compute_content_hash("두 번째 대화")
        assert h1 != h2

    def test_compute_content_hash_matches_manual(self):
        """_compute_content_hash가 hashlib.md5와 동일한 결과 반환"""
        from hyuncello_kg.index.slack_index import _compute_content_hash

        content = "테스트 콘텐츠"
        expected = hashlib.md5(content.encode("utf-8")).hexdigest()
        assert _compute_content_hash(content) == expected

    def test_load_processed_hashes_empty_file(self, tmp_path):
        """kv_store_doc_status.json이 없으면 빈 집합 반환"""
        from hyuncello_kg.index.slack_index import _load_processed_hashes

        result = _load_processed_hashes(str(tmp_path))
        assert result == set()

    def test_load_processed_hashes_collects_processed_only(self, tmp_path):
        """processed 상태인 문서만 hash 수집, failed는 제외"""
        from hyuncello_kg.index.slack_index import _load_processed_hashes

        hash_a = hashlib.md5("문서A".encode()).hexdigest()
        hash_b = hashlib.md5("문서B".encode()).hexdigest()
        hash_c = hashlib.md5("문서C".encode()).hexdigest()

        doc_status = {
            "doc1": {"status": "processed", "content_hash": hash_a},
            "doc2": {"status": "processed", "content_hash": hash_b},
            "doc3": {"status": "failed", "content_hash": hash_c},  # failed → 제외
            "doc4": {"status": "processed"},  # content_hash 없음 → 제외
        }
        status_file = tmp_path / "kv_store_doc_status.json"
        status_file.write_text(json.dumps(doc_status), encoding="utf-8")

        result = _load_processed_hashes(str(tmp_path))
        assert result == {hash_a, hash_b}
        assert hash_c not in result

    def test_load_processed_hashes_invalid_json(self, tmp_path):
        """잘못된 JSON 파일이면 경고 로그 후 빈 집합 반환"""
        from hyuncello_kg.index.slack_index import _load_processed_hashes

        status_file = tmp_path / "kv_store_doc_status.json"
        status_file.write_text("{invalid json", encoding="utf-8")

        result = _load_processed_hashes(str(tmp_path))
        assert result == set()

    def test_load_processed_hashes_non_dict_entry(self, tmp_path):
        """값이 dict가 아닌 항목은 무시"""
        from hyuncello_kg.index.slack_index import _load_processed_hashes

        hash_a = hashlib.md5("유효문서".encode()).hexdigest()
        doc_status = {
            "doc1": {"status": "processed", "content_hash": hash_a},
            "doc2": "not_a_dict",  # 문자열 값 → 무시
            "doc3": 42,  # 정수 값 → 무시
        }
        status_file = tmp_path / "kv_store_doc_status.json"
        status_file.write_text(json.dumps(doc_status), encoding="utf-8")

        result = _load_processed_hashes(str(tmp_path))
        assert result == {hash_a}

    def test_run_slack_index_signature(self):
        """run_slack_index에 dedup, max_concurrency, batch_size 파라미터 존재 확인"""
        from hyuncello_kg.index.slack_index import run_slack_index

        sig = inspect.signature(run_slack_index)
        params = list(sig.parameters.keys())
        assert "dedup" in params, f"dedup 파라미터 없음: {params}"
        assert "max_concurrency" in params, f"max_concurrency 파라미터 없음: {params}"
        assert "batch_size" in params, f"batch_size 파라미터 없음: {params}"

        # 기본값 확인
        assert sig.parameters["dedup"].default is True
        assert sig.parameters["max_concurrency"].default == 6
        assert sig.parameters["batch_size"].default == 50

    @pytest.mark.asyncio
    async def test_dedup_skips_processed_content(self, tmp_path):
        """dedup=True 시 processed_hashes에 있는 content는 스킵"""
        from hyuncello_kg.index.slack_index import _compute_content_hash, _load_processed_hashes

        # 테스트용 Slack MD 파일 생성
        slack_dir = tmp_path / "slack"
        slack_dir.mkdir()

        content_already_indexed = "이미 인덱싱된 문서 내용입니다" + "x" * 30
        content_new = "새로운 문서 내용입니다" + "y" * 30

        (slack_dir / "already.md").write_text(content_already_indexed, encoding="utf-8")
        (slack_dir / "new_doc.md").write_text(content_new, encoding="utf-8")

        # 이미 processed인 문서의 hash를 doc_status에 기록
        existing_hash = _compute_content_hash(content_already_indexed)
        doc_status = {
            "doc_existing": {
                "status": "processed",
                "content_hash": existing_hash,
            }
        }
        workspace = tmp_path / "workspace"
        workspace.mkdir()
        status_file = workspace / "kv_store_doc_status.json"
        status_file.write_text(json.dumps(doc_status), encoding="utf-8")

        # LightRAG ainsert가 호출되면 추적
        ainsert_called_with = []

        class MockLightRAG:
            def __init__(self, **kwargs):
                pass

            async def initialize_storages(self):
                pass

            async def ainsert(self, content):
                ainsert_called_with.append(content)

        # run_slack_index 실행 (mock으로 실제 인덱싱 우회)
        from hyuncello_kg.index import slack_index as si_mod

        mock_config = MagicMock()
        mock_config.paths.resolved.side_effect = lambda k: str(tmp_path / k)
        mock_config.models.llm_fast = "test-model"
        mock_config.lightrag.graph_storage = "Nano"
        mock_config.lightrag.chunk_token_size = 1200
        mock_config.lightrag.chunk_overlap_token_size = 100
        mock_config.lightrag.entity_extraction_use_json = True
        mock_config.lightrag.entity_extract_max_gleaning = 1
        mock_config.lightrag.top_k = 20

        with patch.object(si_mod, "LightRAG", MockLightRAG), \
             patch.object(si_mod, "get_config", return_value=mock_config), \
             patch.object(si_mod, "llm_model_func", AsyncMock()), \
             patch.object(si_mod, "make_embedding_func", return_value=MagicMock()):
            result = await si_mod.run_slack_index(
                working_dir=str(workspace),
                slack_dir=str(slack_dir),
                dedup=True,
                max_concurrency=2,
            )

        # 이미 인덱싱된 문서는 ainsert 호출되지 않음
        assert content_already_indexed not in ainsert_called_with
        # 새 문서는 ainsert 호출됨
        assert content_new in ainsert_called_with
        # dedup_skipped 카운트 확인
        assert result["dedup_skipped"] >= 1

    @pytest.mark.asyncio
    async def test_semaphore_limits_concurrency(self, tmp_path):
        """asyncio.Semaphore(max_concurrency)로 동시 실행 제한 확인"""
        from hyuncello_kg.index import slack_index as si_mod

        # 테스트용 Slack MD 파일 5개 생성
        slack_dir = tmp_path / "slack"
        slack_dir.mkdir()
        for i in range(5):
            (slack_dir / f"doc_{i:03d}.md").write_text(
                f"문서 내용 {i}" + "z" * 30, encoding="utf-8"
            )

        workspace = tmp_path / "workspace"
        workspace.mkdir()

        # 동시 실행 추적
        concurrent_count = 0
        max_observed = 0
        concurrency_lock = asyncio.Lock()

        class MockLightRAG:
            def __init__(self, **kwargs):
                pass

            async def initialize_storages(self):
                pass

            async def ainsert(self, content):
                nonlocal concurrent_count, max_observed
                async with concurrency_lock:
                    concurrent_count += 1
                    if concurrent_count > max_observed:
                        max_observed = concurrent_count
                # 약간의 지연으로 동시성 테스트 가능하게
                await asyncio.sleep(0.01)
                async with concurrency_lock:
                    concurrent_count -= 1

        mock_config = MagicMock()
        mock_config.paths.resolved.side_effect = lambda k: str(tmp_path / k)
        mock_config.models.llm_fast = "test-model"
        mock_config.lightrag.graph_storage = "Nano"
        mock_config.lightrag.chunk_token_size = 1200
        mock_config.lightrag.chunk_overlap_token_size = 100
        mock_config.lightrag.entity_extraction_use_json = True
        mock_config.lightrag.entity_extract_max_gleaning = 1
        mock_config.lightrag.top_k = 20

        max_concurrency = 2

        with patch.object(si_mod, "LightRAG", MockLightRAG), \
             patch.object(si_mod, "get_config", return_value=mock_config), \
             patch.object(si_mod, "llm_model_func", AsyncMock()), \
             patch.object(si_mod, "make_embedding_func", return_value=MagicMock()):
            result = await si_mod.run_slack_index(
                working_dir=str(workspace),
                slack_dir=str(slack_dir),
                dedup=False,
                max_concurrency=max_concurrency,
            )

        # 최대 동시 실행 수가 max_concurrency를 초과하지 않았는지 확인
        assert max_observed <= max_concurrency, (
            f"동시성 제한 위반: 최대 {max_observed}개 동시 실행 (제한: {max_concurrency})"
        )
        # 모든 문서가 인덱싱되었는지 확인
        assert result["indexed"] == 5
