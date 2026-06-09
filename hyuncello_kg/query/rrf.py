"""
RRF (Reciprocal Rank Fusion) 병합 — KG²RAG
"""
from .types import SearchResult


def rrf_merge(ranked_lists: list[list[SearchResult]], k: int = 60) -> list[SearchResult]:
    """Reciprocal Rank Fusion으로 여러 순위 리스트 병합

    동일 doc_id의 점수를 합산하고, 새 SearchResult(score=RRF 합산 점수)를 반환.
    원본 SearchResult.score는 변경하지 않는다(in-place mutation 제거).
    """
    scores: dict[str, float] = {}
    first_result: dict[str, SearchResult] = {}

    for results in ranked_lists:
        for rank, result in enumerate(results, start=1):
            doc_id = result.doc_id
            if doc_id not in scores:
                scores[doc_id] = 0.0
                first_result[doc_id] = result
            scores[doc_id] += 1.0 / (k + rank)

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
