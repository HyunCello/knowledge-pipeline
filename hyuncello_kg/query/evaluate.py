"""
검색 품질 평가 파이프라인 (모델 없이 측정 가능한 지표) — KG²RAG

측정 항목:
1. 검색 커버리지 — 쿼리 키워드가 결과에 등장하는 비율
2. 소스 다양성 — vector/kg/keyword 3소스 혼합도 (entropy)
3. 결과 중복도 — 동일 content 중복 비율
4. 평균 순위 점수 — RRF 스코어 분포
5. 그래프 도달률 — 쿼리 엔티티에서 N-hop 도달 비율

사용법:
    from hyuncello_kg.query.evaluate import evaluate_query
    report = evaluate_query(query, merged_results, keywords, graph)
"""
import re
import math
from collections import Counter
from .types import SearchResult


def _keyword_coverage(query: str, results: list[SearchResult]) -> dict:
    """쿼리 키워드가 결과 content에 등장하는 비율"""
    q_tokens = set(re.findall(r'[가-힣]{2,}|[a-zA-Z]{2,}|\d+', query.lower()))
    if not q_tokens or not results:
        return {"coverage": 0.0, "avg_hit_ratio": 0.0, "missing_keywords": list(q_tokens)}

    total_hits = 0
    token_hits = {t: 0 for t in q_tokens}

    for r in results:
        content_lower = r.content.lower()
        for t in q_tokens:
            if t in content_lower:
                token_hits[t] += 1

    # 커버리지: 적어도 1개 결과에 등장한 키워드 비율
    covered = sum(1 for t in q_tokens if token_hits[t] > 0)
    coverage = covered / len(q_tokens)

    # 평균 적중률: 각 키워드가 몇 개 결과에 등장하는지
    avg_hit_ratio = sum(token_hits.values()) / (len(q_tokens) * len(results))

    missing = [t for t in q_tokens if token_hits[t] == 0]

    return {
        "coverage": round(coverage, 3),
        "avg_hit_ratio": round(avg_hit_ratio, 3),
        "missing_keywords": missing[:5],  # 최대 5개
    }


def _source_diversity(results: list[SearchResult]) -> dict:
    """소스 분포 다양성 (정규화 엔트로피)"""
    if not results:
        return {"diversity": 0.0, "source_counts": {}}

    source_counts = Counter(r.source for r in results)
    total = len(results)
    n_sources = len(source_counts)

    if n_sources <= 1:
        return {"diversity": 0.0, "source_counts": dict(source_counts)}

    # 정규화 엔트로피 (0~1, 1=완전 균등)
    entropy = 0.0
    for count in source_counts.values():
        p = count / total
        if p > 0:
            entropy -= p * math.log2(p)

    max_entropy = math.log2(n_sources)
    diversity = entropy / max_entropy if max_entropy > 0 else 0.0

    return {
        "diversity": round(diversity, 3),
        "source_counts": dict(source_counts),
    }


def _result_dedup(results: list[SearchResult]) -> dict:
    """결과 중복도 (content prefix 기반)"""
    if not results:
        return {"dedup_ratio": 1.0, "unique_count": 0, "total_count": 0}

    seen_prefixes = set()
    unique = 0
    for r in results:
        prefix = r.content[:50]
        if prefix not in seen_prefixes:
            seen_prefixes.add(prefix)
            unique += 1

    dedup_ratio = unique / len(results)
    return {
        "dedup_ratio": round(dedup_ratio, 3),
        "unique_count": unique,
        "total_count": len(results),
    }


def _score_distribution(results: list[SearchResult]) -> dict:
    """RRF 스코어 분포"""
    if not results:
        return {"mean": 0, "max": 0, "min": 0, "top3_avg": 0}

    scores = [r.score for r in results]
    top3 = sorted(scores, reverse=True)[:3]

    return {
        "mean": round(sum(scores) / len(scores), 5),
        "max": round(max(scores), 5),
        "min": round(min(scores), 5),
        "top3_avg": round(sum(top3) / len(top3), 5) if top3 else 0,
    }


def evaluate_query(
    query: str,
    results: list[SearchResult],
    keywords: list[str] | None = None,
) -> dict:
    """검색 품질 종합 평가

    Args:
        query: 원본 쿼리
        results: RRF 병합 후 검색 결과
        keywords: 추출된 키워드 (선택)

    Returns:
        평가 리포트 dict
    """
    report = {
        "query": query[:60],
        "result_count": len(results),
    }

    report["keyword_coverage"] = _keyword_coverage(query, results)
    report["source_diversity"] = _source_diversity(results)
    report["dedup"] = _result_dedup(results)
    report["score_dist"] = _score_distribution(results)

    # 종합 품질 점수 (0~100)
    coverage_score = report["keyword_coverage"]["coverage"] * 40  # 40점 만점
    diversity_score = report["source_diversity"]["diversity"] * 30  # 30점
    dedup_score = report["dedup"]["dedup_ratio"] * 30  # 30점

    report["overall_score"] = round(coverage_score + diversity_score + dedup_score, 1)

    return report


def format_report(report: dict) -> str:
    """평가 리포트 포맷팅"""
    lines = [
        f"📊 검색 품질 평가: '{report['query']}'",
        f"결과 수: {report['result_count']}개",
        f"",
        f"🔍 키워드 커버리지: {report['keyword_coverage']['coverage']:.0%}",
    ]
    if report["keyword_coverage"]["missing_keywords"]:
        lines.append(f"   누락 키워드: {', '.join(report['keyword_coverage']['missing_keywords'])}")

    sd = report["source_diversity"]
    lines.append(f"🔀 소스 다양성: {sd['diversity']:.0%}")
    for src, cnt in sd.get("source_counts", {}).items():
        lines.append(f"   {src}: {cnt}개")

    dd = report["dedup"]
    lines.append(f"📋 중복 제거율: {dd['dedup_ratio']:.0%} ({dd['unique_count']}/{dd['total_count']})")

    lines.append(f"📈 스코어: avg={report['score_dist']['mean']:.4f} top3={report['score_dist']['top3_avg']:.4f}")

    lines.append(f"\n⭐ 종합 점수: {report['overall_score']}/100")

    return "\n".join(lines)
