"""
삼중 쿼리 파이프라인 오케스트레이션 — KG²RAG
벡터(KURE-v1) + KG N-hop(NetworkX) + 키워드(FTS5) → RRF 병합 → LLM 생성

Critical 버그 수정:
- asyncio import 모듈 상단으로 이동
- 삼중 검색 병렬 실행 (asyncio.gather)

fast 모드:
- fast=True: Kiwi 로컬 키워드 추출 + 검색 결과만 반환 (LLM 스킵)
- fast=False: 기존 동작 (LLM 키워드 추출 + LLM 답변 생성)
"""
import asyncio

from ..common.config import get_config
from ..common.keyword_extractor import extract_keywords as kiwi_extract_keywords
from .types import SearchResult, QueryResult
from .vector_search import vector_search
from .graph_search import graph_search
from .keyword_search import keyword_search, build_fts5_index
from .llm_generator import extract_keywords as llm_extract_keywords, generate_answer
from .rrf import rrf_merge


async def triple_query(query: str, top_k: int = 10, fast: bool = False) -> QueryResult:
    """삼중 쿼리: 벡터 + KG + 키워드 → RRF → (fast=False) LLM

    Args:
        query: 질문 텍스트
        top_k: 검색 결과 수
        fast: True=Kiwi 키워드+검색결과만, False=LLM 키워드+LLM 답변생성
    """
    config = get_config()

    print(f"\n{'='*60}")
    print(f"질문: {query}")
    print(f"모드: {'FAST (Kiwi)' if fast else 'NORMAL (LLM)'}")
    print(f"{'='*60}")

    # 1) 키워드 추출 (모드 분기)
    if fast:
        keywords = kiwi_extract_keywords(query)
    else:
        keywords = await llm_extract_keywords(query)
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

    # 3) RRF 병합 (가중치 + 텍스트 오버랩 + 그래프 중심성)
    # KG 결과에서 degree 정보 추출
    graph_degrees = {}
    for r in kg_results:
        if r.metadata and "degree" in r.metadata:
            graph_degrees[r.doc_id] = r.metadata["degree"]

    merged = rrf_merge(
        [vector_results, kg_results, kw_results],
        k=config.query.rrf_k,
        query=query,
        graph_degrees=graph_degrees if graph_degrees else None,
    )
    print(f"RRF 병합: {len(merged)}개")

    # 4) LLM 응답 (fast=False만)
    if fast:
        return QueryResult(
            answer=None,
            search_results=merged,
            vector_count=len(vector_results),
            kg_count=len(kg_results),
            keyword_count=len(kw_results),
            search_only=True,
        )

    answer = await generate_answer(query, merged, max_tokens=config.query.max_context_tokens)

    return QueryResult(
        answer=answer,
        search_results=merged,
        vector_count=len(vector_results),
        kg_count=len(kg_results),
        keyword_count=len(kw_results),
        search_only=False,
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


def triple_query_sync(query: str, top_k: int = 10, fast: bool = False) -> QueryResult:
    """동기 래퍼 — 백그라운드 스레드에서 안전하게 triple_query 실행.

    MemoryProvider prefetch/sync_turn은 동기 컨텍스트에서 호출되므로
    전용 이벤트 루프 대신 이 래퍼를 사용한다.
    백그라운드 스레드에서 호출되므로 asyncio.run()이 안전하다.
    """
    try:
        loop = asyncio.get_running_loop()
    except RuntimeError:
        # 이벤트 루프가 없음 → asyncio.run() 사용
        return asyncio.run(triple_query(query, top_k=top_k, fast=fast))
    else:
        # 이미 이벤트 루프가 실행 중 (메인 스레드 등)
        # 새 이벤트 루프를 별도로 실행
        import concurrent.futures
        with concurrent.futures.ThreadPoolExecutor(max_workers=1) as pool:
            future = pool.submit(asyncio.run, triple_query(query, top_k=top_k, fast=fast))
            return future.result(timeout=30.0)
