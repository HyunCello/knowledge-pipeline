"""
KG²RAG 설정 로더
config/ 디렉토리 기반 자동 로딩 + deep_merge
기존 config.yaml도 하위호환 지원
"""
import os
import yaml
from pathlib import Path
from dataclasses import dataclass, field
from typing import Any
from glob import glob

# 프로젝트 루트 자동 감지 (hyuncello_kg/common/config.py → 3단계 위 = 프로젝트 루트)
PROJECT_ROOT = Path(__file__).resolve().parent.parent.parent


def deep_merge(base: dict, override: dict) -> dict:
    """깊은 병합: override가 base 위에 오버레이"""
    result = base.copy()
    for key, value in override.items():
        if key in result and isinstance(result[key], dict) and isinstance(value, dict):
            result[key] = deep_merge(result[key], value)
        else:
            result[key] = value
    return result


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
class SlackChannelConfig:
    id: str = ""
    name: str = ""


@dataclass
class SlackSourceConfig:
    enabled: bool = True
    token_key: str = "SLACK_USER_TOKEN"
    channels: list = field(default_factory=list)
    thread_merge: bool = True
    include_files: bool = False
    max_messages_per_channel: int | None = None


@dataclass
class LinearTeamConfig:
    key: str = ""
    id: str = ""
    include_comments: bool = True
    include_relations: bool = True


@dataclass
class LinearProjectConfig:
    name: str = ""
    id: str = ""


@dataclass
class LinearSourceConfig:
    enabled: bool = True
    token_key: str = "LINEAR_API_KEY"
    auth_type: str = "bare"
    teams: list = field(default_factory=list)
    projects: list = field(default_factory=list)
    states: list = field(default_factory=list)
    include_cycles: bool = True


@dataclass
class NotionDBConfig:
    name: str = ""
    id: str = ""


@dataclass
class NotionPageConfig:
    name: str = ""
    id: str = ""


@dataclass
class NotionSourceConfig:
    enabled: bool = True
    token_key: str = "NOTION_API_KEY"
    auth_type: str = "bearer"
    api_version: str = "2025-09-03"
    databases: list = field(default_factory=list)
    pages: list = field(default_factory=list)
    include_children: bool = True
    max_depth: int = 3


@dataclass
class IngestRetryConfig:
    max_attempts: int = 3
    backoff_base: float = 2.0


@dataclass
class IngestConfig:
    since: str | None = None
    dry_run: bool = False
    batch_size: int = 200
    retry: IngestRetryConfig = field(default_factory=IngestRetryConfig)
    rate_limit_buffer: float = 0.5
    lag_margin: int = 300


@dataclass
class QueryConfig:
    rrf_k: int = 60
    vector_weight: float = 1.0
    graph_weight: float = 1.0
    keyword_weight: float = 1.0
    graph_hops: int = 2
    max_context_tokens: int = 4000


# ── 하위호환용 SlackConfig (기존 config.slack 접근 지원) ──
@dataclass
class SlackConfig:
    core_channels: list = field(default_factory=list)
    thread_merge: bool = True
    max_messages_per_channel: int | None = None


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
    # 새 source/ingest config
    source_slack: SlackSourceConfig = field(default_factory=SlackSourceConfig)
    source_linear: LinearSourceConfig = field(default_factory=LinearSourceConfig)
    source_notion: NotionSourceConfig = field(default_factory=NotionSourceConfig)
    ingest: IngestConfig = field(default_factory=IngestConfig)

    @classmethod
    def load(cls, config_path: str | Path | None = None) -> "Config":
        """config/ 디렉토리 또는 config.yaml → Config 객체

        우선순위:
        1. config/ 디렉토리가 있으면 디렉토리 기반 로딩
        2. 없으면 기존 config.yaml (하위호환)
        """
        # config_path가 명시적으로 주어진 경우 (기존 로직 유지)
        if config_path is not None:
            config_path = Path(config_path).expanduser()
            raw: dict[str, Any] = {}
            if config_path.exists():
                with open(config_path) as f:
                    raw = yaml.safe_load(f) or {}
            return cls._from_raw(raw)

        # config/ 디렉토리 기반 로딩
        config_dir = PROJECT_ROOT / "config"
        if config_dir.is_dir():
            raw = cls._load_config_dir(config_dir)
        else:
            # 하위호환: 기존 config.yaml
            fallback = PROJECT_ROOT / "config.yaml"
            raw = {}
            if fallback.exists():
                with open(fallback) as f:
                    raw = yaml.safe_load(f) or {}

        return cls._from_raw(raw)

    @classmethod
    def _load_config_dir(cls, config_dir: Path) -> dict[str, Any]:
        """config/ 디렉토리에서 YAML 파일들을 로드하여 병합"""
        merged: dict[str, Any] = {}

        # 1. base.yaml 로드
        base_path = config_dir / "base.yaml"
        if base_path.exists():
            with open(base_path) as f:
                merged = yaml.safe_load(f) or {}

        # 2. models.yaml deep_merge
        models_path = config_dir / "models.yaml"
        if models_path.exists():
            with open(models_path) as f:
                models_data = yaml.safe_load(f) or {}
            merged = deep_merge(merged, models_data)

        # 3. sources/*.yaml → sources.{name} 키 아래 병합
        sources_dir = config_dir / "sources"
        if sources_dir.is_dir():
            sources_data = merged.get("sources", {})
            for src_file in sorted(sources_dir.glob("*.yaml")):
                src_name = src_file.stem  # e.g. "slack", "linear", "notion"
                with open(src_file) as f:
                    src_content = yaml.safe_load(f) or {}
                sources_data[src_name] = src_content
            merged["sources"] = sources_data

        # 4. pipelines/*.yaml → 최상위 키로 병합
        pipelines_dir = config_dir / "pipelines"
        if pipelines_dir.is_dir():
            for pipe_file in sorted(pipelines_dir.glob("*.yaml")):
                with open(pipe_file) as f:
                    pipe_data = yaml.safe_load(f) or {}
                merged = deep_merge(merged, pipe_data)

        return merged

    @classmethod
    def _from_raw(cls, raw: dict[str, Any]) -> "Config":
        """raw dict → Config 객체 변환"""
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

        # 기존 slack 섹션 (하위호환)
        slack_data = raw.get("slack", {})
        # 새 sources.slack 섹션
        sources_data = raw.get("sources", {})
        source_slack_data = sources_data.get("slack", {})
        source_linear_data = sources_data.get("linear", {})
        source_notion_data = sources_data.get("notion", {})

        query_data = raw.get("query", {})
        ingest_data = raw.get("ingest", {})

        # Slack 채널 리스트 정규화 (dict 또는 string 모두 지원)
        core_channels = []
        for ch in slack_data.get("core_channels", []):
            if isinstance(ch, dict):
                core_channels.append(ch)
            else:
                core_channels.append({"name": ch})

        # 새 source_slack 채널 정규화
        source_slack_channels = []
        for ch in source_slack_data.get("channels", []):
            if isinstance(ch, dict):
                source_slack_channels.append(ch)
            else:
                source_slack_channels.append({"name": ch})

        # 기존 SlackConfig (하위호환)
        slack_config = SlackConfig(
            core_channels=core_channels,
            **{k: v for k, v in slack_data.items() if k != "core_channels" and hasattr(SlackConfig, k)}
        )

        # 새 SlackSourceConfig
        source_slack_config = SlackSourceConfig(
            channels=source_slack_channels,
            **{k: v for k, v in source_slack_data.items()
               if k != "channels" and hasattr(SlackSourceConfig, k)}
        )

        # LinearSourceConfig
        linear_teams = []
        for t in source_linear_data.get("teams", []):
            if isinstance(t, dict):
                linear_teams.append(t)
        linear_projects = []
        for p in source_linear_data.get("projects", []):
            if isinstance(p, dict):
                linear_projects.append(p)
        source_linear_config = LinearSourceConfig(
            teams=linear_teams,
            projects=linear_projects,
            **{k: v for k, v in source_linear_data.items()
               if k not in ("teams", "projects") and hasattr(LinearSourceConfig, k)}
        )

        # NotionSourceConfig
        notion_dbs = []
        for d in source_notion_data.get("databases", []):
            if isinstance(d, dict):
                notion_dbs.append(d)
        notion_pages = []
        for p in source_notion_data.get("pages", []):
            if isinstance(p, dict):
                notion_pages.append(p)
        source_notion_config = NotionSourceConfig(
            databases=notion_dbs,
            pages=notion_pages,
            **{k: v for k, v in source_notion_data.items()
               if k not in ("databases", "pages") and hasattr(NotionSourceConfig, k)}
        )

        # IngestConfig
        retry_data = ingest_data.get("retry", {})
        retry_config = IngestRetryConfig(
            **{k: v for k, v in retry_data.items() if hasattr(IngestRetryConfig, k)}
        )
        ingest_config = IngestConfig(
            retry=retry_config,
            **{k: v for k, v in ingest_data.items()
               if k != "retry" and hasattr(IngestConfig, k)}
        )

        config = cls(
            paths=Paths(**{k: v for k, v in paths_data.items() if hasattr(Paths, k)}),
            models=Models(**{k: v for k, v in models_data.items() if hasattr(Models, k)}),
            lightrag=LightRAGConfig(**{k: v for k, v in lightrag_data.items() if hasattr(LightRAGConfig, k)}),
            graph=GraphConfig(**{k: v for k, v in graph_data.items() if hasattr(GraphConfig, k)}),
            obsidian=ObsidianConfig(**{k: v for k, v in obsidian_data.items() if hasattr(ObsidianConfig, k)}),
            slack=slack_config,
            query=QueryConfig(**{k: v for k, v in query_data.items() if hasattr(QueryConfig, k)}),
            api_keys=env,
            source_slack=source_slack_config,
            source_linear=source_linear_config,
            source_notion=source_notion_config,
            ingest=ingest_config,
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
