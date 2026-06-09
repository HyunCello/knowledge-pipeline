"""
API 키 로더
~/.hermes/.env → 환경변수 → config.yaml providers 순서
"""
import os
import yaml
from pathlib import Path

HERMES_ENV = Path(os.path.expanduser("~/.hermes/.env"))
HERMES_CONFIG = Path(os.path.expanduser("~/.hermes/config.yaml"))


def _parse_dotenv(path: Path) -> dict[str, str]:
    """간단 .env 파서"""
    env = {}
    if not path.exists():
        return env
    with open(path) as f:
        for line in f:
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            if "=" in line:
                k, v = line.split("=", 1)
                env[k.strip()] = v.strip().strip("'\"")
    return env


def load_api_key(key_name: str) -> str | None:
    """
    API 키 로드 (3단계 폴백):
    1. 환경변수
    2. ~/.hermes/.env
    3. ~/.hermes/config.yaml providers (정확 매칭)
    """
    # 1. 환경변수
    val = os.environ.get(key_name)
    if val:
        return val

    # 2. .env (정확 키 매칭)
    env = _parse_dotenv(HERMES_ENV)
    if key_name in env:
        return env[key_name]

    # 3. config.yaml providers — 정확 키 매칭만
    if HERMES_CONFIG.exists():
        with open(HERMES_CONFIG) as f:
            cfg = yaml.safe_load(f) or {}
        for _name, provider in cfg.get("providers", {}).items():
            if isinstance(provider, dict) and key_name in provider:
                return provider[key_name]

    return None


def load_llm_credentials() -> tuple[str | None, str]:
    """
    LLM API 자격 증명 로드
    Returns: (api_key, api_base)
    """
    env = _parse_dotenv(HERMES_ENV)

    # 1. 명시적 LLM 키 우선
    api_key = None
    for key in ["AROBOT_API_KEY", "AEIROBOT_LLM_KEY", "API_SERVER_KEY", "GLM_API_KEY", "OPENAI_API_KEY"]:
        if key in env:
            api_key = env[key]
            break

    # 2. load_api_key 폴백
    if not api_key:
        for key in ["AROBOT_API_KEY", "AEIROBOT_LLM_KEY", "API_SERVER_KEY", "GLM_API_KEY"]:
            api_key = load_api_key(key)
            if api_key:
                break

    # 3. None이면 명시적 에러 로깅
    if not api_key:
        import logging
        logging.getLogger("hyuncello_kg").warning("LLM API 키를 찾을 수 없습니다")

    api_base = os.environ.get("OPENAI_BASE_URL", "https://llm.arobot4all.dev/v1")
    return api_key, api_base
