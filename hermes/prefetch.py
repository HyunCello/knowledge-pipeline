"""Query Service — Refine → Retrieve → Merge → Format

prefetch와 search의 읽기 로직을 분리.
MeCab/Kiwi 기반 쿼리 정제 → 멀티쿼리 검색 → 중복 제거 → 포맷팅
"""
import logging
import threading
from typing import Any

from .sync_turn import _pos_tag, _USE_KIWI

logger = logging.getLogger("hermes.memory.hyuncello_kg.prefetch")

# prefetch 쿼리 정제용 불용어
_QUERY_NOISE_WORDS = frozenset({
    "이유", "조사", "확인", "분석", "검색", "실행", "처리", "설정", "변경",
    "문제", "방법", "내용", "결과", "상태", "정보", "작업", "사항", "요청",
    "관련", "해당", "주요", "전체", "개별", "기본", "최신", "필요", "가능",
    "이거", "저거", "그거", "이런", "저런", "그런", "어떤", "무슨",
    "해봐", "알아", "해봐", "볼까", "할까", "해줘", "알려",
})


def refine_query(query: str) -> tuple[str, list[str]]:
    """형태소 분석으로 핵심 키워드만 추출해 쿼리 정제
    
    Multi-query 변형:
    1. 원본 쿼리 (그대로)
    2. 핵심 키워드만 (불용어 제거)
    3. 가장 긴 키워드 (단일 엔티티 검색 보강)
    
    Returns:
        (refined_query, variants) 튜플
    """
    try:
        keywords = []
        for word, tag in _pos_tag(query):
            if tag in ('NNG', 'NNP', 'SL', 'SN') and len(word) >= 2:
                if word in _QUERY_NOISE_WORDS:
                    continue
                if tag == 'NNG' and len(word) < 3:
                    continue
                keywords.append(word)
        
        if keywords:
            refined = " ".join(keywords)
            variants = [query, refined]
            if len(keywords) >= 2:
                longest = max(keywords, key=len)
                variants.append(longest)
            logger.debug(f"쿼리 정제: '{query[:40]}' → '{refined}', 변형={len(variants)}")
            return refined, variants
    except Exception:
        pass
    return query, [query]


def make_query_variants(query: str) -> list[str]:
    """search용 쿼리 변형 생성 (Kiwi 기반)"""
    variants = [query]
    try:
        from ...core.common.keyword_extractor import extract_keywords
        keywords = extract_keywords(query)
        if keywords:
            refined = " ".join(keywords)
            variants.append(refined)
            if len(keywords) >= 2:
                longest = max(keywords, key=len)
                variants.append(longest)
    except Exception:
        pass
    return variants


def search_multi(kg_client, query: str, top_k: int = 10) -> list[dict]:
    """멀티쿼리 검색 — 변형별 검색 후 중복 제거하여 병합"""
    # triple_query_sync 직접 검색
    if kg_client._triple_query_sync is None:
        if not kg_client.ensure_triple_query():
            logger.error("search_multi: triple_query_sync 미초기화")
            return []
    
    variants = kg_client._make_query_variants(query)
    all_results = []
    seen_keys = set()
    
    for q in variants:
        tqs = kg_client._triple_query_sync
        if tqs is None:
            continue
        try:
            result = tqs(q, top_k=top_k, fast=True)
            if result and result.answer and result.answer[:50] not in seen_keys:
                seen_keys.add(result.answer[:50])
                all_results.append({"answer": result.answer, "kg_count": result.kg_count})
            for sr in (result.search_results if result else []):
                key = sr.content[:50] if sr.content else ""
                if key and key not in seen_keys:
                    seen_keys.add(key)
                    all_results.append({"content": sr.content, "score": sr.score, "source": sr.source})
        except Exception as e:
            logger.debug(f"search_multi 변형 '{q[:20]}' 실패: {e}")
            continue
    
    return all_results[:top_k]


def format_prefetch_results(results: list[dict]) -> str:
    """검색 결과를 prefetch 포맷으로 변환"""
    if not results:
        return ""
    
    parts = []
    seen = set()
    for r in results[:12]:
        if not isinstance(r, dict):
            continue
        
        answer = r.get("answer", "")
        content = r.get("content", "") or r.get("description", "")
        entity = r.get("entity", "")
        score = r.get("score", 0)
        origin = r.get("origin", "")
        origin_tag = f" [{origin}]" if origin and origin != "unknown" else ""
        
        if answer:
            key = answer[:50]
            if key not in seen:
                seen.add(key)
                parts.append(f"- {answer[:200]}")
        elif entity:
            key = entity[:50]
            if key not in seen:
                seen.add(key)
                parts.append(f"- {entity}: {content[:120]}{origin_tag}")
        elif content:
            key = content[:50]
            if key not in seen:
                seen.add(key)
                score_tag = f" ({score:.2f})" if score else ""
                parts.append(f"- {content[:180]}{score_tag}{origin_tag}")
    
    if parts:
        return "[KG 회상]\n" + "\n".join(parts[:6])
    return ""


class PrefetchManager:
    """백그라운드 prefetch 스레드 관리
    
    패턴:
    - Honcho: First-turn join (긴 타임아웃)
    - Holographic: 소비 후 리셋 (_prefetch_result = "")
    - Supermemory: 중복 제거 (seen 집합)
    """
    
    FIRST_TURN_TIMEOUT = 2.0
    WARM_JOIN_TIMEOUT = 1.5
    
    def __init__(self, kg_client, breaker):
        self._kg = kg_client
        self._breaker = breaker
        self._prefetch_result: str = ""
        self._prefetch_lock = threading.Lock()
        self._prefetch_thread: threading.Thread | None = None
        self._first_turn: bool = True
        self._shutdown_flag = False
    
    def start(self, query: str) -> None:
        """백그라운드 prefetch 스레드 시작"""
        if self._shutdown_flag or self._breaker.is_open():
            return
        
        # 이전 prefetch 스레드 대기 (최대 2초)
        if self._prefetch_thread and self._prefetch_thread.is_alive():
            self._prefetch_thread.join(timeout=2.0)
        
        def _do_prefetch():
            try:
                refined_query, variants = refine_query(query)
                
                all_results = []
                seen_keys = set()
                
                for q in variants:
                    results = search_multi(self._kg, q, top_k=5)
                    for r in results:
                        if not isinstance(r, dict):
                            continue
                        key = (r.get("entity", "") or r.get("content", "") or r.get("answer", ""))[:50]
                        if key and key in seen_keys:
                            continue
                        if key:
                            seen_keys.add(key)
                        all_results.append(r)
                
                logger.info(f"prefetch 완료: query='{refined_query[:40]}' variants={len(variants)} total={len(all_results)}")
                
                result_text = format_prefetch_results(all_results)
                with self._prefetch_lock:
                    self._prefetch_result = result_text
                
                if result_text:
                    logger.info(f"prefetch 결과: {len(result_text)}자")
                else:
                    logger.info("prefetch: 결과 없음")
                
                self._breaker.record_success()
            except Exception as e:
                logger.error(f"prefetch 오류: {e}")
                self._breaker.record_failure()
                with self._prefetch_lock:
                    self._prefetch_result = ""
        
        self._prefetch_thread = threading.Thread(target=_do_prefetch, daemon=True, name="kg-prefetch")
        self._prefetch_thread.start()
    
    def get(self) -> str:
        """캐시된 prefetch 결과 반환. 첫 턴은 join 대기."""
        if self._prefetch_thread and self._prefetch_thread.is_alive():
            timeout = self.FIRST_TURN_TIMEOUT if self._first_turn else self.WARM_JOIN_TIMEOUT
            self._prefetch_thread.join(timeout=timeout)
            if self._prefetch_thread.is_alive():
                logger.info(f"prefetch 스레드가 {timeout:.1f}s 후에도 실행 중")
        
        with self._prefetch_lock:
            result = self._prefetch_result
            self._prefetch_result = ""  # 소비 후 리셋
        return result
    
    def mark_first_turn_done(self) -> None:
        self._first_turn = False
    
    def shutdown(self) -> None:
        self._shutdown_flag = True
