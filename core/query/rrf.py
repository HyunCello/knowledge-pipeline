"""
RRF (Reciprocal Rank Fusion) 병합 + Heuristic Reranking — KG²RAG

개선:
- 소스별 가중치 (vector > kg > keyword)
- 그래프 중심성 보너스 (deg >= 5인 엔티티 가중)
- 쿼리-결과 텍스트 오버랩 점수 (BM25-like term overlap)
"""
import re
from .types import SearchResult

# ── 소스별 RRF 가중치 ──
_SOURCE_WEIGHTS = {
    "vector": 1.2,   # 의미 유사도 — 가장 신뢰
    "kg": 1.0,       # 그래프 구조 — 기본
    "keyword": 0.8,  # 키워드 매칭 — 보조
}

# ── 텍스트 오버랩 점수 (쿼리 토큰이 결과에 얼마나 등장하는지) ──
def _text_overlap_score(query: str, content: str) -> float:
    """쿼리 토큰이 content에 등장하는 비율 (0.0 ~ 1.0)"""
    q_tokens = set(re.findall(r'[가-힣]{2,}|[a-zA-Z]{2,}|\d+', query.lower()))
    if not q_tokens:
        return 0.0
    c_lower = content.lower()
    hits = sum(1 for t in q_tokens if t in c_lower)
    return hits / len(q_tokens)


def rrf_merge(
    ranked_lists: list[list[SearchResult]],
    k: int = 60,
    query: str = "",
    graph_degrees: dict[str, int] | None = None,
) -> list[SearchResult]:
    """가중치 RRF + 텍스트 오버랩 + 그래프 중심성 reranking

    Args:
        ranked_lists: 각 소스의 순위 리스트
        k: RRF 상수 (default 60)
        query: 원본 쿼리 (텍스트 오버랩 계산용)
        graph_degrees: doc_id → degree 매핑 (중심성 보너스)
    """
    scores: dict[str, float] = {}
    first_result: dict[str, SearchResult] = {}
    source_map: dict[str, str] = {}  # doc_id → 첫 등장 소스

    for results in ranked_lists:
        for rank, result in enumerate(results, start=1):
            doc_id = result.doc_id
            source = result.source or "keyword"
            weight = _SOURCE_WEIGHTS.get(source, 1.0)

            if doc_id not in scores:
                scores[doc_id] = 0.0
                first_result[doc_id] = result
                source_map[doc_id] = source

            # 가중치 RRF 점수
            scores[doc_id] += weight / (k + rank)

    # ── Reranking 보너스 ──
    for doc_id in scores:
        bonus = 0.0

        # 1) 텍스트 오버랩 (쿼리 토큰이 결과에 많이 등장할수록 높음)
        if query:
            overlap = _text_overlap_score(query, first_result[doc_id].content)
            bonus += overlap * 0.02  # RRF 스케일에 맞춘 작은 보너스

        # 2) 그래프 중심성 (deg >= 5인 엔티티는 신뢰도 높음)
        if graph_degrees:
            deg = graph_degrees.get(doc_id, 0)
            if deg >= 10:
                bonus += 0.015
            elif deg >= 5:
                bonus += 0.008

        scores[doc_id] += bonus

    # 점수 순 정렬
    sorted_ids = sorted(scores, key=lambda d: scores[d], reverse=True)

    # 새 SearchResult 생성 (원본 mutation 없음)
    merged: list[SearchResult] = []
    for doc_id in sorted_ids:
        orig = first_result[doc_id]
        merged.append(SearchResult(
            doc_id=orig.doc_id,
            content=orig.content,
            score=scores[doc_id],
            source=orig.source,
        ))

    return merged
