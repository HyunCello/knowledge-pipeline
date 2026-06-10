"""
LLM 키워드 추출 + 응답 생성 — KG²RAG

Critical 버그 수정:
- async 함수에서 동기 httpx.post 사용 → httpx.AsyncClient 사용
"""
import httpx

from ..common.config import get_config
from ..common.api import load_llm_credentials
from .types import SearchResult


async def extract_keywords(query: str) -> list[str]:
    """GLM-5.1-Instant로 질문에서 키워드/엔티티 추출"""
    config = get_config()
    api_key, api_base = load_llm_credentials()

    async with httpx.AsyncClient(timeout=30) as client:
        resp = await client.post(
            f"{api_base}/chat/completions",
            headers={"Authorization": f"Bearer {api_key}", "Content-Type": "application/json"},
            json={
                "model": config.models.llm_fast,
                "messages": [
                    {"role": "system", "content": "질문에서 검색에 사용할 핵심 키워드와 엔티티명을 추출하세요. 쉼표로 구분해서만 답하세요. 예: SW2, 히어로즈컵, 로봇축구"},
                    {"role": "user", "content": query}
                ],
                "temperature": 0.0,
                "max_tokens": 100,
            },
        )

    if resp.status_code != 200:
        return query.split()
    text = resp.json()["choices"][0]["message"]["content"]
    keywords = [k.strip() for k in text.split(",") if k.strip()]
    return keywords if keywords else query.split()


async def generate_answer(query: str, context: list[SearchResult], max_tokens: int = 2048) -> str:
    """검색 결과를 컨텍스트로 LLM 응답 생성"""
    config = get_config()
    api_key, api_base = load_llm_credentials()

    context_text = ""
    for i, r in enumerate(context[:15], start=1):
        context_text += f"\n[{i}] ({r.source}) {r.content}\n"

    async with httpx.AsyncClient(timeout=120) as client:
        resp = await client.post(
            f"{api_base}/chat/completions",
            headers={"Authorization": f"Bearer {api_key}", "Content-Type": "application/json"},
            json={
                "model": config.models.llm,
                "messages": [
                    {"role": "system", "content": "다음 컨텍스트를 바탕으로 질문에 한국어로 답하세요. 컨텍스트에 없는 정보는 '정보 없음'이라고 하세요. 출처(vector/kg/keyword)를 참고하여 답변의 근거를 밝히세요."},
                    {"role": "user", "content": f"질문: {query}\n\n컨텍스트:\n{context_text}"}
                ],
                "temperature": 0.3,
                "max_tokens": max_tokens,
            },
        )

    if resp.status_code != 200:
        return f"응답 생성 에러: {resp.status_code}"
    return resp.json()["choices"][0]["message"]["content"]
