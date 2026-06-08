"""
KG²RAG 설정 로더
config.yaml + .env 병합 → 단일 Config 객체
"""
import os
import yaml
from pathlib import Path
from dataclasses import dataclass, field
from typing import Any

# 프로젝트 루트 자동 감지
PROJECT_ROOT = Path(__file__).parent.parent


def _load_dotenv(path: str | Path) -> dict[str, str]:
    """간단 .env 파서 (python-dotenv 의존성 없이)"""
    env = {}
    p = Path(path).expanduser()
    if not p.exists():
        return env
    with open(p) as f:
        for line in f:
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            if "=" in line:
                k, v = line.split("=", 1)
                env[k.strip()] = v.strip().strip("'\"")
    return env


@dataclass
class Paths:
    vault: str = ""
    lightrag_workspace: str = ""
    obsidian_e: str = "wiki/e"
    obsidian_moc: str = "wiki/_moc"
    obsidian_sources: str = "wiki/sources"
    obsidian_analyses: str = "wiki/analyses"
    slack_state: str = "data/slack_state.json"
    linear_state: str = "data/linear_state.json"
    notion_state: str = "data/notion_state.json"

    def resolved(self, key: str) -> Path:
        """경로를 절대경로로 변환"""
        val = getattr(self, key)
        return Path(os.path.expanduser(val))


@dataclass
class Models:
    llm: str = "GLM-5.1"
    llm_fast: str = "GLM-5.1-Instant"
    embed: str = "KURE-v1"
    api_base: str = "https://llm.arobot4all.dev/v1"
    embed_dim: int = 1024


@dataclass
class LightRAGConfig:
    chunk_token_size: int = 900
    chunk_overlap_token_size: int = 100
    entity_extraction_use_json: bool = True
    entity_extract_max_gleaning: int = 1
    top_k: int = 20
    graph_storage: str = "NetworkXStorage"


@dataclass
class GraphConfig:
    noise_threshold: int = 1
    obsidian_threshold: int = 3
    dedup_case_insensitive: bool = True


@dataclass
class ObsidianConfig:
    degree_threshold: int = 3
    max_links_per_relation: int = 20
    frontmatter_required: list = field(default_factory=lambda: ["type", "entity_type", "kg_id", "degree"])


@dataclass
class SlackConfig:
    core_channels: list = field(default_factory=list)
    thread_merge: bool = True
    max_messages_per_channel: int | None = None


@dataclass
class QueryConfig:
    rrf_k: int = 60
    vector_weight: float = 1.0
    graph_weight: float = 1.0
    keyword_weight: float = 1.0
    graph_hops: int = 2
    max_context_tokens: int = 4000


@dataclass
class Config:
    paths: Paths = field(default_factory=Paths)
    models: Models = field(default_factory=Models)
    lightrag: LightRAGConfig = field(default_factory=LightRAGConfig)
    graph: GraphConfig = field(default_factory=GraphConfig)
    obsidian: ObsidianConfig = field(default_factory=ObsidianConfig)
    slack: SlackConfig = field(default_factory=SlackConfig)
    query: QueryConfig = field(default_factory=QueryConfig)
    api_keys: dict = field(default_factory=dict)

    @classmethod
    def load(cls, config_path: str | Path | None = None) -> "Config":
        """config.yaml + .env → Config 객체"""
        # config.yaml 로드
        if config_path is None:
            config_path = PROJECT_ROOT / "config.yaml"
        config_path = Path(config_path).expanduser()

        raw: dict[str, Any] = {}
        if config_path.exists():
            with open(config_path) as f:
                raw = yaml.safe_load(f) or {}

        # .env 로드 (API 키)
        dotenv_paths = [
            PROJECT_ROOT / ".env",
            Path(os.path.expanduser("~/.hermes/.env")),
        ]
        env = {}
        for dp in dotenv_paths:
            env.update(_load_dotenv(dp))

        # 섹션별 dataclass 생성
        paths_data = raw.get("paths", {})
        models_data = raw.get("models", {})
        lightrag_data = raw.get("lightrag", {})
        graph_data = raw.get("graph", {})
        obsidian_data = raw.get("obsidian", {})
        slack_data = raw.get("slack", {})
        query_data = raw.get("query", {})

        # Slack 채널 리스트 정규화 (dict 또는 string 모두 지원)
        core_channels = []
        for ch in slack_data.get("core_channels", []):
            if isinstance(ch, dict):
                core_channels.append(ch)
            else:
                core_channels.append({"name": ch})

        config = cls(
            paths=Paths(**{k: v for k, v in paths_data.items() if hasattr(Paths, k)}),
            models=Models(**{k: v for k, v in models_data.items() if hasattr(Models, k)}),
            lightrag=LightRAGConfig(**{k: v for k, v in lightrag_data.items() if hasattr(LightRAGConfig, k)}),
            graph=GraphConfig(**{k: v for k, v in graph_data.items() if hasattr(GraphConfig, k)}),
            obsidian=ObsidianConfig(**{k: v for k, v in obsidian_data.items() if hasattr(ObsidianConfig, k)}),
            slack=SlackConfig(core_channels=core_channels, **{k: v for k, v in slack_data.items() if k != "core_channels" and hasattr(SlackConfig, k)}),
            query=QueryConfig(**{k: v for k, v in query_data.items() if hasattr(QueryConfig, k)}),
            api_keys=env,
        )

        return config

    def get_api_key(self, name: str) -> str | None:
        """API 키 조회: 정확 매칭 → .env → 환경변수"""
        # .env에서 정확 매칭
        if name in self.api_keys:
            return self.api_keys[name]
        # 대소문자 무시 매칭 (정확 매칭 실패 시만)
        lower_name = name.lower()
        for key, val in self.api_keys.items():
            if key.lower() == lower_name:
                return val
        # 환경변수
        return os.environ.get(name)


# 싱글톤 인스턴스 (지연 로딩)
_config: Config | None = None


def get_config() -> Config:
    """전역 Config 인스턴스 반환"""
    global _config
    if _config is None:
        _config = Config.load()
    return _config
