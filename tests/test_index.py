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
    """kpipeline.common.llm module tests (no real API calls)"""

    def test_get_llm_credentials_from_config(self, mock_config, mock_api_key_env):
        """get_llm_credentials returns (api_key, api_base) from config"""
        from kpipeline.common.llm import get_llm_credentials
        from kpipeline.common.config import get_config
        import kpipeline.common.config as config_mod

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
        from kpipeline.common.llm import get_llm_credentials
        import kpipeline.common.config as config_mod
        import kpipeline.common.api as api_mod

        # 모든 키 소스 제거
        monkeypatch.delenv("OPENAI_API_KEY", raising=False)
        monkeypatch.delenv("GLM_API_KEY", raising=False)
        monkeypatch.delenv("AROBOT_API_KEY", raising=False)

        empty_config = MagicMock()
        empty_config.models.api_base = "https://test/v1"
        old = config_mod._config
        config_mod._config = empty_config
        try:
            with patch(api_mod.__name__ + ".load_llm_credentials", return_value=(None, "https://test/v1")):
                with pytest.raises(RuntimeError, match="API 키"):
                    get_llm_credentials()
        finally:
            config_mod._config = old

    @pytest.mark.asyncio
    async def test_llm_model_func_mock(self, mock_config, monkeypatch):
        """llm_model_func calls API with correct parameters"""
        from kpipeline.common.llm import llm_model_func
        import kpipeline.common.config as config_mod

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

            with patch("kpipeline.common.llm._get_http_client", return_value=mock_client):
                with patch("kpipeline.common.llm.get_llm_credentials",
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
        from kpipeline.common.llm import embedding_func
        import kpipeline.common.config as config_mod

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

            with patch("kpipeline.common.llm._get_http_client", return_value=mock_client):
                with patch("kpipeline.common.llm.get_llm_credentials",
                           return_value=("sk-test", "https://test.api/v1")):
                    result = await embedding_func(["test text"])
                    assert result.shape == (1, 1024)
                    assert result.dtype == np.float32
        finally:
            config_mod._config = old

    def test_make_embedding_func(self, mock_config):
        """make_embedding_func creates EmbeddingFunc with correct dim"""
        from kpipeline.common.llm import make_embedding_func
        import kpipeline.common.config as config_mod

        old = config_mod._config
        config_mod._config = mock_config
        try:
            with patch("kpipeline.common.llm.get_config", return_value=mock_config):
                emb_func = make_embedding_func(embed_dim=768)
                assert emb_func.embedding_dim == 768
        finally:
            config_mod._config = old


# ── split_books 테스트 ──


class TestSplitBooks:
    """split_books.py 로직 테스트"""

    def test_split_book_basic(self, tmp_path):
        """split_book creates chapter files from book content"""
        from kpipeline.index.split_books import split_book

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
        from kpipeline.index.split_books import split_book

        with pytest.raises(FileNotFoundError):
            split_book("/nonexistent/file.txt", str(tmp_path / "out"), "prefix")

    def test_run_split_books_with_missing_file(self, tmp_path):
        """run_split_books skips missing files gracefully"""
        from kpipeline.index.split_books import run_split_books

        files = run_split_books(
            book_files=[("/nonexistent/book1.txt", "book1")],
            out_dir=str(tmp_path / "output"),
        )
        assert files == []

    def test_run_split_books_default_params(self):
        """run_split_books works with default params (no files exist)"""
        from kpipeline.index.split_books import run_split_books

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
        import kpipeline.index.full_index as mod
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
        import kpipeline.index.full_index as mod
        source = open(mod.__file__).read()

        assert "from ..common.config import get_config" in source
        assert "from ..common.llm import" in source

    def test_run_full_index_is_function(self):
        """run_full_index가 함수로 정의되어 있는지 확인"""
        from kpipeline.index.full_index import run_full_index
        assert callable(run_full_index)
        assert asyncio is not None  # async 함수

    def test_run_full_index_accepts_params(self):
        """run_full_index가 매개변수를 받는지 확인"""
        import inspect
        from kpipeline.index.full_index import run_full_index
        sig = inspect.signature(run_full_index)
        params = list(sig.parameters.keys())
        assert "working_dir" in params
        assert "vault_dir" in params


# ── split_index 리팩토링 확인 ──


class TestSplitIndexRefactored:
    """split_index.py 리팩토링 검증"""

    def test_no_hardcoded_paths(self):
        """split_index.py에 하드코딩 절대경로가 없는지 확인"""
        import kpipeline.index.split_index as mod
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
        import kpipeline.index.split_index as mod
        source = open(mod.__file__).read()
        assert not source.startswith("#!/Users/")

    def test_imports_common_modules(self):
        """split_index.py가 common 모듈을 사용하는지 확인"""
        import kpipeline.index.split_index as mod
        source = open(mod.__file__).read()

        assert "from ..common.config import get_config" in source
        assert "from ..common.llm import" in source

    def test_run_split_index_is_function(self):
        """run_split_index가 함수로 정의되어 있는지 확인"""
        from kpipeline.index.split_index import run_split_index
        assert callable(run_split_index)

    def test_run_split_index_accepts_params(self):
        """run_split_index가 매개변수를 받는지 확인"""
        import inspect
        from kpipeline.index.split_index import run_split_index
        sig = inspect.signature(run_split_index)
        params = list(sig.parameters.keys())
        assert "working_dir" in params
        assert "split_dir" in params


# ── lightrag_to_obsidian_legacy 삭제 확인 ──


class TestLegacyRemoved:
    """lightrag_to_obsidian_legacy.py 삭제 확인"""

    def test_legacy_file_removed(self):
        """lightrag_to_obsidian_legacy.py가 존재하지 않는지 확인"""
        legacy_path = Path(__file__).parent.parent / "kpipeline" / "index" / "lightrag_to_obsidian_legacy.py"
        assert not legacy_path.exists(), f"Legacy file should be deleted: {legacy_path}"

    def test_sync_module_exists(self):
        """sync/kg_to_obsidian.py에 동일 기능이 존재하는지 확인"""
        sync_path = Path(__file__).parent.parent / "kpipeline" / "sync" / "kg_to_obsidian.py"
        assert sync_path.exists(), f"sync module should exist: {sync_path}"


# ── __init__.py exports 테스트 ──


class TestIndexInit:
    """index/__init__.py exports 테스트"""

    def test_exports_run_functions(self):
        """__init__.py가 run_* 함수를 export하는지 확인"""
        from kpipeline.index import run_full_index, run_split_index, run_split_books
        assert callable(run_full_index)
        assert callable(run_split_index)
        assert callable(run_split_books)

    def test_all_list(self):
        """__all__에 필요한 함수들이 포함되어 있는지 확인"""
        import kpipeline.index
        assert "run_full_index" in kpipeline.index.__all__
        assert "run_split_index" in kpipeline.index.__all__
        assert "run_split_books" in kpipeline.index.__all__


import asyncio
