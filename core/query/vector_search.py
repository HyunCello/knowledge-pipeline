"""
벡터 검색 — KG²RAG
KURE-v1 임베딩 → 코사인 유사도로 상위 청크 검색

Critical 버그 수정:
- async 함수에서 동기 httpx.Client 사용 → httpx.AsyncClient (커넥션 풀링)
- 매 쿼리마다 vdb_chunks.json 전체 로드 + base64 디코딩 + numpy 행렬 생성 → 싱글톤 캐싱
"""
import asyncio
import json
import base64

import httpx
import numpy as np

from ..common.config import get_config
from ..common.api import load_llm_credentials
from .types import SearchResult


# ── 임베딩 매트릭스 싱글톤 캐시 ──
class _EmbeddingCache:
    """vdb_chunks.json 임베딩 매트릭스 캐시 (최초 1회만 로드)"""

    def __init__(self):
        self._chunk_list: list[dict] | None = None
        self._emb_matrix: np.ndarray | None = None
        self._loaded_path: str | None = None

    def load(self, chunks_path, embed_dim: int):
        """캐시가 없으면 파일에서 로드"""
        path_str = str(chunks_path)
        if self._loaded_path == path_str and self._chunk_list is not None:
            return

        with open(chunks_path) as f:
            vdb = json.load(f)

        chunk_list = vdb.get("data", [])
        matrix_b64 = vdb.get("matrix", "")

        if not chunk_list or not matrix_b64:
            self._chunk_list = []
            self._emb_matrix = None
            self._loaded_path = path_str
            return

        matrix_bytes = base64.b64decode(matrix_b64)
        n = len(chunk_list)
        dim = vdb.get("embedding_dim", embed_dim)
        emb_matrix = np.frombuffer(matrix_bytes, dtype=np.float32).reshape(n, dim)

        # numpy 배열은 read-only 버퍼에서 생성될 수 있으므로 복사
        self._chunk_list = chunk_list
        self._emb_matrix = emb_matrix.copy()
        self._loaded_path = path_str

    @property
    def chunk_list(self) -> list[dict]:
        return self._chunk_list or []

    @property
    def emb_matrix(self) -> np.ndarray | None:
        return self._emb_matrix

    def invalidate(self):
        """캐시 무효화 (vdb 갱신 후 호출)"""
        self._chunk_list = None
        self._emb_matrix = None
        self._loaded_path = None


_embedding_cache = _EmbeddingCache()


def invalidate_embedding_cache() -> None:
    """임베딩 캐시 무효화 (vdb 갱신 후 호출)"""
    _embedding_cache.invalidate()


async def vector_search(query: str, top_k: int = 10) -> list[SearchResult]:
    """KURE-v1 임베딩 → 코사인 유사도로 상위 청크 검색"""
    config = get_config()
    api_key, api_base = load_llm_credentials()

    # 쿼리 임베딩 (AsyncClient 사용)
    async with httpx.AsyncClient(timeout=120) as client:
        resp = await client.post(
            f"{api_base}/embeddings",
            headers={"Authorization": f"Bearer {api_key}", "Content-Type": "application/json"},
            json={"model": config.models.embed, "input": [query]}
        )

    if resp.status_code != 200:
        return []
    query_emb = np.array(resp.json()["data"][0]["embedding"], dtype=np.float32)

    # VDB 로드 (캐시 사용)
    workspace = config.paths.resolved("lightrag_workspace")
    chunks_path = workspace / "vdb_chunks.json"
    if not chunks_path.exists():
        return []

    _embedding_cache.load(chunks_path, config.models.embed_dim)
    chunk_list = _embedding_cache.chunk_list
    emb_matrix = _embedding_cache.emb_matrix

    if not chunk_list or emb_matrix is None:
        return []

    # 코사인 유사도
    query_norm = query_emb / (np.linalg.norm(query_emb) + 1e-10)
    emb_norms = emb_matrix / (np.linalg.norm(emb_matrix, axis=1, keepdims=True) + 1e-10)
    cos_sims = emb_norms @ query_norm

    top_indices = np.argsort(cos_sims)[::-1][:top_k]

    results = []
    for idx in top_indices:
        chunk_info = chunk_list[idx]
        chunk_id = chunk_info.get("__id__", f"chunk_{idx}")
        content = chunk_info.get("content", "")
        if isinstance(content, dict):
            content = json.dumps(content, ensure_ascii=False)
        results.append(SearchResult(
            doc_id=chunk_id,
            content=str(content)[:500],
            score=float(cos_sims[idx]),
            source="vector"
        ))

    return results
