"""
공통 pytest fixture — 테스트용 config, mock API 키, 임시 디렉토리, 샘플 GraphML
"""
import os
import json
import pytest
import yaml
import networkx as nx
from pathlib import Path
from unittest.mock import patch


# ── mock API 키 ──
MOCK_API_KEYS = {
    "SLACK_USER_TOKEN": "xoxp-test-fake-token-12345",
    "OPENAI_API_KEY": "sk-test-fake-openai-key",
    "GLM_API_KEY": "sk-test-fake-glm-key",
}


# ── 샘플 GraphML 생성 헬퍼 ──
def _build_sample_graph() -> nx.Graph:
    """
    테스트용 작은 KG 그래프 (10노드 / 12엣지)
    노드: person, organization, concept, artifact, other
    노이즈 노드 포함 (filename, status_value 등)
    """
    G = nx.Graph()

    # 정상 노드
    nodes = [
        ("n0", {"entity_id": "김유현", "entity_type": "person", "description": "로봇연구소 소장"}),
        ("n1", {"entity_id": "하비", "entity_type": "person", "description": "로봇연구원"}),
        ("n2", {"entity_id": "AROBOT", "entity_type": "organization", "description": "AI 로봇 회사"}),
        ("n3", {"entity_id": "SW2", "entity_type": "organization", "description": "SW2 팀"}),
        ("n4", {"entity_id": "ALICE DAIM", "entity_type": "concept", "description": "자율지능시스템"}),
        ("n5", {"entity_id": "히어로즈컵", "entity_type": "event", "description": "로봇축구 대회"}),
        ("n6", {"entity_id": "Kim Yuhyeon", "entity_type": "person", "description": "김유현 영문명"}),
        ("n7", {"entity_id": "로봇축구", "entity_type": "concept", "description": "FIRA 로봇축구"}),
        ("n8", {"entity_id": "김 유현", "entity_type": "person", "description": "김유현 띄어쓰기 변종"}),
        # 노이즈 노드들 (cleaner 테스트용)
        ("n_noise1", {"entity_id": "config.yaml", "entity_type": "other", "description": "filename noise"}),
        ("n_noise2", {"entity_id": "true", "entity_type": "other", "description": "status_value noise"}),
        ("n_noise3", {"entity_id": "0x1a2b", "entity_type": "other", "description": "short_hex noise"}),
        ("n_noise4", {"entity_id": "42", "entity_type": "other", "description": "pure_number noise"}),
    ]
    for nid, data in nodes:
        G.add_node(nid, **data)

    # 엣지
    edges = [
        ("n0", "n2", {"relation": "소속"}),
        ("n0", "n3", {"relation": "리더"}),
        ("n1", "n2", {"relation": "소속"}),
        ("n1", "n3", {"relation": "멤버"}),
        ("n3", "n4", {"relation": "개발"}),
        ("n3", "n5", {"relation": "참가"}),
        ("n0", "n6", {"relation": "동일인"}),
        ("n5", "n7", {"relation": "관련"}),
        ("n1", "n7", {"relation": "연구"}),
        ("n0", "n1", {"relation": "협력"}),
        ("n_noise1", "n0", {"relation": "mentions"}),
        ("n_noise2", "n1", {"relation": "mentions"}),
    ]
    for u, v, data in edges:
        G.add_edge(u, v, **data)

    return G


# ── 샘플 Slack 메시지 ──
SAMPLE_SLACK_MESSAGES = [
    {
        "ts": "1700000000.000001",
        "user": "U001",
        "text": "SW2 스프린트 리뷰합니다",
        "thread_ts": "1700000000.000001",
    },
    {
        "ts": "1700000001.000002",
        "user": "U002",
        "text": "히어로즈컵 준비 상황 공유합니다",
        "thread_ts": "1700000000.000001",
    },
    {
        "ts": "1700000002.000003",
        "user": "U003",
        "text": "독립 메시지입니다",
    },
]


# ── Fixtures ──


@pytest.fixture
def mock_env(monkeypatch, tmp_path):
    """테스트용 .env 파일 (mock API 키)"""
    env_file = tmp_path / ".env"
    lines = [f"{k}={v}" for k, v in MOCK_API_KEYS.items()]
    env_file.write_text("\n".join(lines))
    return env_file


@pytest.fixture
def mock_config(tmp_path, mock_env):
    """테스트용 Config 객체 (임시 디렉토리 기반)"""
    from hyuncello_kg.core.common.config import Config, Paths, Models, QueryConfig

    vault = tmp_path / "vault"
    vault.mkdir()
    workspace = tmp_path / "workspace"
    workspace.mkdir()

    config = Config(
        paths=Paths(
            vault=str(vault),
            lightrag_workspace=str(workspace),
            obsidian_e="wiki/e",
            obsidian_moc="wiki/_moc",
            obsidian_sources="wiki/sources",
            obsidian_analyses="wiki/analyses",
            slack_state="data/slack_state.json",
        ),
        api_keys=MOCK_API_KEYS.copy(),
    )
    return config


@pytest.fixture
def tmp_dir(tmp_path):
    """테스트용 임시 디렉토리"""
    return tmp_path


@pytest.fixture
def sample_graph() -> nx.Graph:
    """테스트용 샘플 KG 그래프"""
    return _build_sample_graph()


@pytest.fixture
def sample_graphml(tmp_path, sample_graph) -> Path:
    """샘플 GraphML 파일 경로"""
    graphml_path = tmp_path / "test_graph.graphml"
    nx.write_graphml(sample_graph, str(graphml_path))
    return graphml_path


@pytest.fixture
def sample_slack_messages():
    """테스트용 Slack 메시지 리스트"""
    return SAMPLE_SLACK_MESSAGES.copy()


@pytest.fixture
def mock_user_map():
    """테스트용 유저 ID → 이름 매핑"""
    return {
        "U001": "김유현",
        "U002": "하비",
        "U003": "옵저버",
    }


@pytest.fixture
def mock_api_key_env(monkeypatch):
    """환경변수로 mock API 키 설정"""
    for k, v in MOCK_API_KEYS.items():
        monkeypatch.setenv(k, v)
    return MOCK_API_KEYS


@pytest.fixture
def mock_config_yaml(tmp_path):
    """테스트용 config.yaml 파일"""
    config_data = {
        "paths": {
            "vault": str(tmp_path / "vault"),
            "lightrag_workspace": str(tmp_path / "workspace"),
        },
        "models": {
            "llm": "GLM-5.1",
            "llm_fast": "GLM-5.1-Instant",
            "embed": "KURE-v1",
        },
        "query": {
            "rrf_k": 60,
        },
    }
    config_path = tmp_path / "config.yaml"
    with open(config_path, "w") as f:
        yaml.dump(config_data, f)
    return config_path
