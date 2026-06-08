"""
test_common.py — config load, api key loader, embed_client mock tests
"""
import os
import pytest
from pathlib import Path
from unittest.mock import patch, MagicMock
import numpy as np


# ── Config load tests ──


class TestConfigLoad:
    """kpipeline.common.config module tests"""

    def test_config_load_defaults(self, mock_config_yaml):
        """Config can be created without config.yaml using defaults"""
        from kpipeline.common.config import Config

        config = Config.load(config_path="/nonexistent/config.yaml")
        assert config.models.llm == "GLM-5.1"
        assert config.models.embed == "KURE-v1"
        assert config.query.rrf_k == 60

    def test_config_load_from_yaml(self, mock_config_yaml, tmp_path):
        """Config loads from yaml file"""
        from kpipeline.common.config import Config

        config = Config.load(config_path=mock_config_yaml)
        assert config.paths.vault == str(tmp_path / "vault")
        assert config.models.llm == "GLM-5.1"
        assert config.query.rrf_k == 60

    def test_config_get_api_key_from_env(self, mock_config, mock_api_key_env):
        """API key lookup from api_keys dict"""
        key = mock_config.get_api_key("SLACK_USER_TOKEN")
        assert key is not None
        assert key.startswith("xoxp-")

    def test_config_get_api_key_from_environ(self, mock_config, monkeypatch):
        """API key lookup from environment variable (fallback)"""
        monkeypatch.setenv("MY_TEST_KEY", "test-value-123")
        key = mock_config.get_api_key("MY_TEST_KEY")
        assert key == "test-value-123"

    def test_config_get_api_key_missing(self, mock_config):
        """Missing key returns None"""
        key = mock_config.get_api_key("NONEXISTENT_KEY_XYZ")
        assert key is None

    def test_paths_resolved(self, mock_config, tmp_path):
        """Paths.resolved() returns absolute Path"""
        vault_path = mock_config.paths.resolved("vault")
        assert isinstance(vault_path, Path)
        assert str(vault_path) == str(tmp_path / "vault")

    def test_slack_config_channels_normalization(self):
        """Slack core_channels normalization (string to dict)"""
        from kpipeline.common.config import Config
        import yaml

        config_data = {
            "slack": {
                "core_channels": ["channel-a", "channel-b"],
                "thread_merge": True,
            }
        }
        with open("/tmp/test_slack_config.yaml", "w") as f:
            yaml.dump(config_data, f)

        config = Config.load(config_path="/tmp/test_slack_config.yaml")
        assert len(config.slack.core_channels) == 2
        assert config.slack.core_channels[0] == {"name": "channel-a"}

        # cleanup
        os.unlink("/tmp/test_slack_config.yaml")


# ── API key loader tests ──


class TestApiKeyLoader:
    """kpipeline.common.api module tests"""

    def test_load_api_key_from_environ(self, monkeypatch):
        """Load API key from environment variable (highest priority)"""
        from kpipeline.common.api import load_api_key

        monkeypatch.setenv("TEST_SLACK_KEY", "xoxp-from-env")
        key = load_api_key("TEST_SLACK_KEY")
        assert key == "xoxp-from-env"

    def test_load_api_key_from_dotenv(self, monkeypatch, tmp_path):
        """Load API key from .env file"""
        from kpipeline.common.api import load_api_key

        # Remove from env
        monkeypatch.delenv("MY_SPECIAL_KEY", raising=False)

        # Create temp .env file
        env_path = tmp_path / ".env"
        env_path.write_text("MY_SPECIAL_KEY=secret-value-42\n")

        # Patch HERMES_ENV to temp path
        with patch("kpipeline.common.api.HERMES_ENV", env_path):
            key = load_api_key("MY_SPECIAL_KEY")
            assert key == "secret-value-42"

    def test_load_api_key_missing(self, monkeypatch):
        """Missing key returns None"""
        from kpipeline.common.api import load_api_key

        monkeypatch.delenv("SURELY_NONEXISTENT_KEY_999", raising=False)
        with patch("kpipeline.common.api.HERMES_ENV", Path("/nonexistent/.env")):
            with patch("kpipeline.common.api.HERMES_CONFIG", Path("/nonexistent/config.yaml")):
                key = load_api_key("SURELY_NONEXISTENT_KEY_999")
                assert key is None

    def test_load_llm_credentials(self, monkeypatch, tmp_path):
        """Load LLM credentials"""
        from kpipeline.common.api import load_llm_credentials

        monkeypatch.delenv("OPENAI_API_KEY", raising=False)
        monkeypatch.delenv("OPENAI_BASE_URL", raising=False)

        env_path = tmp_path / ".env"
        env_path.write_text("OPENAI_API_KEY=sk-test-llm-key\nAROBOT_API_KEY=sk-arobot-key\n")

        with patch("kpipeline.common.api.HERMES_ENV", env_path):
            api_key, api_base = load_llm_credentials()
            assert api_key is not None
            assert api_base == "https://llm.arobot4all.dev/v1"


# ── EmbedClient mock tests ──


class TestEmbedClient:
    """kpipeline.common.embed_client module tests (no real API calls)"""

    def test_embed_client_init_with_explicit_params(self):
        """EmbedClient init with explicit parameters"""
        from kpipeline.common.embed_client import EmbedClient

        client = EmbedClient(api_key="sk-test", api_base="https://test.api/v1")
        assert client.api_key == "sk-test"
        assert client.api_base == "https://test.api/v1"
        assert client.model == "KURE-v1"

    def test_embed_mock_response(self, monkeypatch):
        """Embed with mock httpx response"""
        from kpipeline.common.embed_client import EmbedClient

        client = EmbedClient(api_key="sk-test", api_base="https://test.api/v1")

        # httpx.post mock
        mock_embedding = [0.1] * 1024  # 1024-dim dummy vector
        mock_resp = MagicMock()
        mock_resp.status_code = 200
        mock_resp.raise_for_status = MagicMock()
        mock_resp.json.return_value = {
            "data": [{"index": 0, "embedding": mock_embedding}]
        }

        with patch("httpx.post", return_value=mock_resp):
            result = client.embed("test text")
            assert result.shape == (1, 1024)
            assert result.dtype == np.float32

    def test_embed_string_input(self, monkeypatch):
        """String input gets converted to list before embed"""
        from kpipeline.common.embed_client import EmbedClient

        client = EmbedClient(api_key="sk-test", api_base="https://test.api/v1")

        mock_embedding = [0.2] * 1024
        mock_resp = MagicMock()
        mock_resp.status_code = 200
        mock_resp.raise_for_status = MagicMock()
        mock_resp.json.return_value = {
            "data": [{"index": 0, "embedding": mock_embedding}]
        }

        with patch("httpx.post", return_value=mock_resp):
            result = client.embed("single string")
            assert result.shape == (1, 1024)

    def test_cosine_search_mock(self):
        """cosine_search with mock embed validates ranking logic"""
        from kpipeline.common.embed_client import EmbedClient

        client = EmbedClient(api_key="sk-test", api_base="https://test.api/v1")

        # 5-doc corpus (1024-dim)
        corpus = np.random.randn(5, 1024).astype(np.float32)
        # Make query embedding similar to doc 2
        query_vec = corpus[2:3].copy()

        mock_resp = MagicMock()
        mock_resp.status_code = 200
        mock_resp.raise_for_status = MagicMock()
        mock_resp.json.return_value = {
            "data": [{"index": 0, "embedding": query_vec.flatten().tolist()}]
        }

        with patch("httpx.post", return_value=mock_resp):
            results = client.cosine_search("test", corpus, top_k=3)
            assert len(results) == 3
            # Doc 2 should be top-1
            assert results[0][0] == 2
