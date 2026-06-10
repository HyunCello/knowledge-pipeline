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
    """hyuncello_kg.core.common.config module tests"""

    def test_config_load_defaults(self, mock_config_yaml):
        """Config can be created without config.yaml using defaults"""
        from hyuncello_kg.core.common.config import Config

        config = Config.load(config_path="/nonexistent/config.yaml")
        assert config.models.llm == "GLM-5.1"
        assert config.models.embed == "KURE-v1"
        assert config.query.rrf_k == 60

    def test_config_load_from_yaml(self, mock_config_yaml, tmp_path):
        """Config loads from yaml file"""
        from hyuncello_kg.core.common.config import Config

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

    def test_slack_config_channels_normalization(self, tmp_path):
        """Slack core_channels normalization (string to dict)"""
        from hyuncello_kg.core.common.config import Config
        import yaml

        config_data = {
            "slack": {
                "core_channels": ["channel-a", "channel-b"],
                "thread_merge": True,
            }
        }
        config_file = tmp_path / "test_slack_config.yaml"
        config_file.write_text(yaml.dump(config_data))

        config = Config.load(config_path=str(config_file))
        assert len(config.slack.core_channels) == 2
        assert config.slack.core_channels[0] == {"name": "channel-a"}

    def test_config_load_from_directory(self, tmp_path):
        """Config loads from config/ directory structure"""
        from hyuncello_kg.core.common.config import Config

        # Create config/ directory structure
        config_dir = tmp_path / "config"
        config_dir.mkdir()
        sources_dir = config_dir / "sources"
        sources_dir.mkdir()
        pipelines_dir = config_dir / "pipelines"
        pipelines_dir.mkdir()

        # base.yaml
        (config_dir / "base.yaml").write_text(
            "paths:\n  vault: '/tmp/vault'\n  lightrag_workspace: '/tmp/workspace'\n"
            "lightrag:\n  chunk_token_size: 900\n"
            "obsidian:\n  degree_threshold: 3\n"
        )
        # models.yaml
        (config_dir / "models.yaml").write_text(
            "models:\n  llm: 'GLM-5.1'\n  embed: 'KURE-v1'\n  api_base: 'https://test.dev/v1'\n  embed_dim: 1024\n"
        )
        # sources/slack.yaml
        (sources_dir / "slack.yaml").write_text(
            "enabled: true\ntoken_key: 'SLACK_USER_TOKEN'\nchannels:\n  - id: 'C123'\n    name: 'test-ch'\n"
            "thread_merge: true\nmax_messages_per_channel: null\n"
        )
        # sources/linear.yaml
        (sources_dir / "linear.yaml").write_text(
            "enabled: true\ntoken_key: 'LINEAR_API_KEY'\nteams:\n  - key: 'SW2'\n    id: 'abc-123'\n"
        )
        # pipelines/graph.yaml
        (pipelines_dir / "graph.yaml").write_text(
            "graph:\n  noise_threshold: 1\n  obsidian_threshold: 3\n  dedup_case_insensitive: true\n"
        )
        # pipelines/query.yaml
        (pipelines_dir / "query.yaml").write_text(
            "query:\n  rrf_k: 60\n  vector_weight: 1.0\n"
        )
        # pipelines/ingest.yaml
        (pipelines_dir / "ingest.yaml").write_text(
            "ingest:\n  batch_size: 200\n  retry:\n    max_attempts: 3\n    backoff_base: 2\n"
        )

        # Patch PROJECT_ROOT to tmp_path
        with patch("hyuncello_kg.core.common.config.PROJECT_ROOT", tmp_path):
            config = Config.load()

        # Verify base paths
        assert config.paths.vault == "/tmp/vault"
        assert config.lightrag.chunk_token_size == 900
        assert config.obsidian.degree_threshold == 3

        # Verify models
        assert config.models.llm == "GLM-5.1"
        assert config.models.api_base == "https://test.dev/v1"

        # Verify source_slack
        assert config.source_slack.enabled is True
        assert config.source_slack.token_key == "SLACK_USER_TOKEN"
        assert len(config.source_slack.channels) == 1
        assert config.source_slack.channels[0]["name"] == "test-ch"
        assert config.source_slack.thread_merge is True

        # Verify source_linear
        assert config.source_linear.enabled is True
        assert len(config.source_linear.teams) == 1
        assert config.source_linear.teams[0]["key"] == "SW2"

        # Verify graph
        assert config.graph.noise_threshold == 1

        # Verify query
        assert config.query.rrf_k == 60

        # Verify ingest
        assert config.ingest.batch_size == 200
        assert config.ingest.retry.max_attempts == 3

    def test_config_backward_compat_yaml(self, mock_config_yaml):
        """Config still loads from single config.yaml (backward compat)"""
        from hyuncello_kg.core.common.config import Config

        config = Config.load(config_path=mock_config_yaml)
        assert config.paths.vault is not None
        assert config.models.llm == "GLM-5.1"
        # source_slack defaults when no sources/ section
        assert config.source_slack.enabled is True
        assert config.source_slack.channels == []

    def test_deep_merge(self):
        """deep_merge correctly overlays nested dicts"""
        from hyuncello_kg.core.common.config import deep_merge

        base = {"a": 1, "b": {"c": 2, "d": 3}, "e": 5}
        override = {"b": {"c": 99}, "f": 6}
        result = deep_merge(base, override)
        assert result == {"a": 1, "b": {"c": 99, "d": 3}, "e": 5, "f": 6}

    def test_source_slack_from_directory(self, tmp_path):
        """source_slack config loaded from sources/slack.yaml"""
        from hyuncello_kg.core.common.config import Config

        config_dir = tmp_path / "config"
        config_dir.mkdir()
        sources_dir = config_dir / "sources"
        sources_dir.mkdir()

        (config_dir / "base.yaml").write_text("paths:\n  vault: '/tmp/v'\n")
        (sources_dir / "slack.yaml").write_text(
            "enabled: true\ntoken_key: 'SLACK_TOKEN'\nchannels:\n  - id: 'C1'\n    name: 'ch1'\n"
            "thread_merge: false\ninclude_files: true\nmax_messages_per_channel: 100\n"
        )

        with patch("hyuncello_kg.core.common.config.PROJECT_ROOT", tmp_path):
            config = Config.load()

        assert config.source_slack.token_key == "SLACK_TOKEN"
        assert config.source_slack.thread_merge is False
        assert config.source_slack.include_files is True
        assert config.source_slack.max_messages_per_channel == 100

    def test_source_notion_from_directory(self, tmp_path):
        """source_notion config loaded from sources/notion.yaml"""
        from hyuncello_kg.core.common.config import Config

        config_dir = tmp_path / "config"
        config_dir.mkdir()
        sources_dir = config_dir / "sources"
        sources_dir.mkdir()

        (config_dir / "base.yaml").write_text("paths:\n  vault: '/tmp/v'\n")
        (sources_dir / "notion.yaml").write_text(
            "enabled: true\ntoken_key: 'NOTION_KEY'\napi_version: '2025-09-03'\n"
            "databases:\n  - name: 'test-db'\n    id: 'abc-123'\npages: []\n"
            "include_children: true\nmax_depth: 3\n"
        )

        with patch("hyuncello_kg.core.common.config.PROJECT_ROOT", tmp_path):
            config = Config.load()

        assert config.source_notion.enabled is True
        assert config.source_notion.api_version == "2025-09-03"
        assert len(config.source_notion.databases) == 1
        assert config.source_notion.max_depth == 3


# ── API key loader tests ──


class TestApiKeyLoader:
    """hyuncello_kg.core.common.api module tests"""

    def test_load_api_key_from_environ(self, monkeypatch):
        """Load API key from environment variable (highest priority)"""
        from hyuncello_kg.core.common.api import load_api_key

        monkeypatch.setenv("TEST_SLACK_KEY", "xoxp-from-env")
        key = load_api_key("TEST_SLACK_KEY")
        assert key == "xoxp-from-env"

    def test_load_api_key_from_dotenv(self, monkeypatch, tmp_path):
        """Load API key from .env file"""
        from hyuncello_kg.core.common.api import load_api_key

        # Remove from env
        monkeypatch.delenv("MY_SPECIAL_KEY", raising=False)

        # Create temp .env file
        env_path = tmp_path / ".env"
        env_path.write_text("MY_SPECIAL_KEY=secret-value-42\n")

        # Patch HERMES_ENV to temp path
        with patch("hyuncello_kg.core.common.api.HERMES_ENV", env_path):
            key = load_api_key("MY_SPECIAL_KEY")
            assert key == "secret-value-42"

    def test_load_api_key_missing(self, monkeypatch):
        """Missing key returns None"""
        from hyuncello_kg.core.common.api import load_api_key

        monkeypatch.delenv("SURELY_NONEXISTENT_KEY_999", raising=False)
        with patch("hyuncello_kg.core.common.api.HERMES_ENV", Path("/nonexistent/.env")):
            with patch("hyuncello_kg.core.common.api.HERMES_CONFIG", Path("/nonexistent/config.yaml")):
                key = load_api_key("SURELY_NONEXISTENT_KEY_999")
                assert key is None

    def test_load_llm_credentials(self, monkeypatch, tmp_path):
        """Load LLM credentials"""
        from hyuncello_kg.core.common.api import load_llm_credentials

        monkeypatch.delenv("OPENAI_API_KEY", raising=False)
        monkeypatch.delenv("OPENAI_BASE_URL", raising=False)

        env_path = tmp_path / ".env"
        env_path.write_text("OPENAI_API_KEY=sk-test-llm-key\nAROBOT_API_KEY=sk-arobot-key\n")

        with patch("hyuncello_kg.core.common.api.HERMES_ENV", env_path):
            api_key, api_base = load_llm_credentials()
            assert api_key is not None
            assert api_base == "https://llm.arobot4all.dev/v1"


# ── EmbedClient mock tests ──


class TestEmbedClient:
    """hyuncello_kg.core.common.embed_client module tests (no real API calls)"""

    def test_embed_client_init_with_explicit_params(self):
        """EmbedClient init with explicit parameters"""
        from hyuncello_kg.core.common.embed_client import EmbedClient

        client = EmbedClient(api_key="sk-test", api_base="https://test.api/v1")
        assert client.api_key == "sk-test"
        assert client.api_base == "https://test.api/v1"
        assert client.model == "KURE-v1"

    def test_embed_mock_response(self, monkeypatch):
        """Embed with mock httpx response"""
        from hyuncello_kg.core.common.embed_client import EmbedClient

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
        from hyuncello_kg.core.common.embed_client import EmbedClient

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
        from hyuncello_kg.core.common.embed_client import EmbedClient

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
