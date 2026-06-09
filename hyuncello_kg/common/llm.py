"""
LightRAG 호환 LLM / Embedding 함수 래퍼
common.config + common.api 기반 — 하드코딩 없음
"""
import logging
import httpx
import numpy as np
from .config import get_config
from .api import load_llm_credentials

logger = logging.getLogger("hyuncello_kg.llm")

# ── 모듈 수준 httpx 클라이언트 (지연 초기화) ──
_http_client: httpx.Client | None = None


def _get_http_client() -> httpx.Client:
    global _http_client
    if _http_client is None:
        _http_client = httpx.Client(timeout=180)
    return _http_client


def get_llm_credentials() -> tuple[str, str]:
    """Config에서 API 자격 증명 로드 (common.api 위임)"""
    config = get_config()
    api_key, api_base = load_llm_credentials()
    # api_base를 config.yaml models 섹션에서 오버라이드 가능
    cfg_base = config.models.api_base
    if cfg_base:
        api_base = cfg_base
    if not api_key:
        raise RuntimeError("LLM API 키를 찾을 수 없습니다 — .env 또는 config.yaml providers 확인")
    return api_key, api_base


async def llm_model_func(
    prompt: str,
    system_prompt: str | None = None,
    history_messages: list[dict] | None = None,
    **kwargs,
) -> str:
    """
    LightRAG 호환 비동기 LLM 호출 함수

    Args:
        prompt: 사용자 프롬프트
        system_prompt: 시스템 프롬프트 (선택)
        history_messages: 대화 이력 (선택)
        **kwargs: temperature, max_tokens 등

    Returns:
        LLM 응답 텍스트
    """
    config = get_config()
    api_key, api_base = get_llm_credentials()
    model = kwargs.pop("model", None) or config.models.llm

    messages: list[dict] = []
    if system_prompt:
        messages.append({"role": "system", "content": system_prompt})
    for msg in (history_messages or []):
        messages.append(msg)
    messages.append({"role": "user", "content": prompt})

    client = _get_http_client()
    resp = client.post(
        f"{api_base}/chat/completions",
        headers={
            "Authorization": f"Bearer {api_key}",
            "Content-Type": "application/json",
        },
        json={
            "model": model,
            "messages": messages,
            "temperature": kwargs.get("temperature", 0.0),
            "max_tokens": kwargs.get("max_tokens", 2048),
        },
    )
    if resp.status_code != 200:
        raise RuntimeError(f"LLM API error: {resp.status_code} {resp.text[:200]}")
    return resp.json()["choices"][0]["message"]["content"]


async def embedding_func(texts: list[str]) -> np.ndarray:
    """
    LightRAG 호환 비동기 임베딩 함수

    Args:
        texts: 임베딩할 텍스트 리스트

    Returns:
        numpy 배열 (shape: [n_texts, embed_dim])
    """
    config = get_config()
    api_key, api_base = get_llm_credentials()
    model = config.models.embed

    client = _get_http_client()
    resp = client.post(
        f"{api_base}/embeddings",
        headers={
            "Authorization": f"Bearer {api_key}",
            "Content-Type": "application/json",
        },
        json={"model": model, "input": texts},
    )
    if resp.status_code != 200:
        raise RuntimeError(f"Embedding API error: {resp.status_code} {resp.text[:200]}")
    return np.array(
        [item["embedding"] for item in resp.json()["data"]],
        dtype=np.float32,
    )


def make_embedding_func(embed_dim: int | None = None, max_token_size: int = 8192):
    """
    LightRAG EmbeddingFunc 래퍼 생성

    Args:
        embed_dim: 임베딩 차원 (None이면 config.models.embed_dim 사용)
        max_token_size: 최대 토큰 크기

    Returns:
        lightrag.utils.EmbeddingFunc 인스턴스
    """
    from lightrag.utils import EmbeddingFunc

    config = get_config()
    dim = embed_dim or config.models.embed_dim

    return EmbeddingFunc(
        embedding_dim=dim,
        max_token_size=max_token_size,
        func=embedding_func,
    )
