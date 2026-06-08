"""
삼중 쿼리 파이프라인 오케스트레이션 — KG²RAG
벡터(KURE-v1) + KG N-hop(NetworkX) + 키워드(FTS5) → RRF 병합 → LLM 생성

Critical 버그 수정:
- asyncio import 모듈 상단으로 이동
- 삼중 검색 병렬 실행 (asyncio.gather)
"""
import asyncio

from ..common.config import get_config
from .types import SearchResult, QueryResult
from .vector_search import vector_search
from .graph_search import graph_search
from .keyword_search import keyword_search, build_fts5_index
from .llm_generator import extract_keywords, generate_answer
from .rrf import rrf_merge


async def triple_query(query: str, top_k: int = 10) -> QueryResult:
    """삼중 쿼리: 벡터 + KG + 키워드 → RRF → LLM"""
    config = get_config()

    print(f"\n{'='*60}")
    print(f"질문: {query}")
    print(f"{'='*60}")

    # 1) 키워드 추출
    keywords = await extract_keywords(query)
    print(f"키워드: {keywords}")

    # 2) 삼중 검색 (병렬)
    vector_results, kg_results, kw_results = await asyncio.gather(
        vector_search(query, top_k=top_k),
        asyncio.to_thread(graph_search, keywords, config.query.graph_hops, top_k),
        asyncio.to_thread(keyword_search, " ".join(keywords), top_k),
    )

    print(f"벡터: {len(vector_results)}개")
    print(f"KG: {len(kg_results)}개")
    print(f"키워드: {len(kw_results)}개")

    # 3) RRF 병합
    merged = rrf_merge([vector_results, kg_results, kw_results], k=config.query.rrf_k)
    print(f"RRF 병합: {len(merged)}개")

    # 4) LLM 응답
    answer = await generate_answer(query, merged, max_tokens=config.query.max_context_tokens)

    return QueryResult(
        answer=answer,
        search_results=merged,
        vector_count=len(vector_results),
        kg_count=len(kg_results),
        keyword_count=len(kw_results),
    )


# ── CLI 진입점 ──
async def main():
    """FTS5 인덱스 구축 + 테스트 쿼리"""
    print("FTS5 인덱스 구축 중...")
    count = build_fts5_index()
    print(f"FTS5: {count}개 청크 인덱싱 완료")

    queries = [
        "SW2 팀은 어떤 일을 하나?",
        "히어로즈컵 준비 상황 어때?",
        "AROBOT 조직 구조가 어떻게 돼?",
        "김유현의 역할은?",
    ]

    for q in queries:
        result = await triple_query(q)
        print(f"\n{'='*60}")
        print(f"답변: {result.answer[:500]}")
        print(f"검색: 벡터 {result.vector_count} + KG {result.kg_count} + 키워드 {result.keyword_count}")
        for i, sr in enumerate(result.search_results[:3], start=1):
            print(f"  [{i}] ({sr.source}) {sr.doc_id}: {sr.content[:80]}...")
        print()


if __name__ == "__main__":
    asyncio.run(main())
