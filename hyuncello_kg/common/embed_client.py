"""
KURE-v1 임베딩 클라이언트
OpenAI 호환 API로 임베딩 요청
"""
import numpy as np
import httpx
from .api import load_llm_credentials


class EmbedClient:
    """KURE-v1 (bge-m3) 임베딩 클라이언트"""

    def __init__(self, model: str = "KURE-v1", api_base: str | None = None, api_key: str | None = None):
        self.model = model
        if api_key is None or api_base is None:
            key, base = load_llm_credentials()
            self.api_key = api_key or key
            self.api_base = api_base or base
        else:
            self.api_key = api_key
            self.api_base = api_base

    def embed(self, texts: list[str] | str) -> np.ndarray:
        """
        텍스트 → 임베딩 벡터
        Args:
            texts: 단일 문자열 또는 문자열 리스트
        Returns:
            numpy 배열 (shape: [n_texts, 1024])
        """
        if isinstance(texts, str):
            texts = [texts]

        resp = httpx.post(
            f"{self.api_base}/embeddings",
            headers={"Authorization": f"Bearer {self.api_key}"},
            json={"model": self.model, "input": texts},
            timeout=60,
        )
        resp.raise_for_status()
        data = resp.json()

        embeddings = []
        for item in sorted(data["data"], key=lambda x: x["index"]):
            embeddings.append(item["embedding"])

        return np.array(embeddings, dtype=np.float32)

    def cosine_search(self, query: str, corpus: np.ndarray, top_k: int = 20) -> list[tuple[int, float]]:
        """
        코사인 유사도 검색
        Args:
            query: 쿼리 문자열
            corpus: 코퍼스 임베딩 행렬 (n_docs, dim)
            top_k: 상위 k개
        Returns:
            [(index, score), ...] 리스트
        """
        q_vec = self.embed(query)  # (1, dim)

        # 코사인 유사도
        norms = np.linalg.norm(corpus, axis=1, keepdims=True)
        norms = np.where(norms == 0, 1, norms)
        corpus_normed = corpus / norms
        query_norm = q_vec / np.linalg.norm(q_vec)

        scores = (corpus_normed @ query_norm.T).flatten()
        top_indices = np.argsort(scores)[::-1][:top_k]

        return [(int(i), float(scores[i])) for i in top_indices]
