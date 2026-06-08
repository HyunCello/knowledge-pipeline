"""
삼중 쿼리 파이프라인 — KG²RAG
벡터(KURE-v1) + KG N-hop(NetworkX) + 키워드(FTS5) → RRF 병합 → LLM 생성

모듈 구조:
- vector_search.py: KURE-v1 코사인 검색
- graph_search.py: NetworkX N-hop 탐색
- keyword_search.py: FTS5 전문검색
- llm_generator.py: 키워드 추출 + 컨텍스트 → LLM 응답
- triple_query.py: 전체 파이프라인 오케스트레이션
"""
import os
import json
import sqlite3
import base64
import httpx
import numpy as np
import networkx as nx
from dataclasses import dataclass, field
from ..common.config import get_config
from ..common.api import load_llm_credentials


# ── 데이터 클래스 ──
@dataclass
class SearchResult:
    doc_id: str
    content: str
    score: float
    source: str  # "vector" | "kg" | "keyword"


@dataclass
class QueryResult:
    answer: str
    search_results: list[SearchResult] = field(default_factory=list)
    vector_count: int = 0
    kg_count: int = 0
    keyword_count: int = 0


# ── 공통 클라이언트 ──
def _get_http_client() -> httpx.Client:
    config = get_config()
    api_key, api_base = load_llm_credentials()
    return httpx.Client(
        base_url=api_base,
        headers={"Authorization": f"Bearer {api_key}"},
        timeout=120,
    )


# ── 1. 벡터 검색 ──
async def vector_search(query: str, top_k: int = 10) -> list[SearchResult]:
    """KURE-v1 임베딩 → 코사인 유사도로 상위 청크 검색"""
    config = get_config()
    api_key, api_base = load_llm_credentials()
    client = httpx.Client(timeout=120)

    # 쿼리 임베딩
    resp = client.post(
        f"{api_base}/embeddings",
        headers={"Authorization": f"Bearer {api_key}", "Content-Type": "application/json"},
        json={"model": config.models.embed, "input": [query]}
    )
    if resp.status_code != 200:
        return []
    query_emb = np.array(resp.json()["data"][0]["embedding"], dtype=np.float32)

    # VDB 로드
    workspace = config.paths.resolved("lightrag_workspace")
    chunks_path = workspace / "vdb_chunks.json"
    if not chunks_path.exists():
        return []

    with open(chunks_path) as f:
        vdb = json.load(f)

    chunk_list = vdb.get("data", [])
    matrix_b64 = vdb.get("matrix", "")
    dim = vdb.get("embedding_dim", config.models.embed_dim)
    if not chunk_list or not matrix_b64:
        return []

    # base64 디코딩
    matrix_bytes = base64.b64decode(matrix_b64)
    n = len(chunk_list)
    emb_matrix = np.frombuffer(matrix_bytes, dtype=np.float32).reshape(n, dim)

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


# ── 2. KG N-hop 검색 ──
def graph_search(query_entities: list[str], max_hops: int = 2, top_k: int = 10) -> list[SearchResult]:
    """NetworkX 그래프에서 엔티티 주변 N-hop 서브그래프 검색"""
    config = get_config()
    workspace = config.paths.resolved("lightrag_workspace")

    # clean2 → clean → 원본 순서로 시도
    for suffix in ["_clean2", "_clean", ""]:
        graph_path = workspace / f"graph_chunk_entity_relation{suffix}.graphml"
        if graph_path.exists():
            break
    else:
        return []

    G = nx.read_graphml(str(graph_path))

    # 엔티티 매칭
    matched_nodes = set()
    for node_id, data in G.nodes(data=True):
        node_name = data.get("entity_id", str(node_id)).lower()
        for qe in query_entities:
            if qe.lower() in node_name or node_name in qe.lower():
                matched_nodes.add(node_id)

    if not matched_nodes:
        return []

    # N-hop 탐색
    subgraph_nodes = set(matched_nodes)
    frontier = matched_nodes
    for _ in range(max_hops):
        next_frontier = set()
        for node in frontier:
            for neighbor in G.neighbors(node):
                if neighbor not in subgraph_nodes:
                    next_frontier.add(neighbor)
                    subgraph_nodes.add(neighbor)
        frontier = next_frontier

    # 관계 정보 추출
    results = []
    seen = set()
    for node_id in list(subgraph_nodes)[:top_k * 3]:
        data = G.nodes[node_id]
        entity_name = data.get("entity_id", str(node_id))
        description = data.get("description", "")

        relations = []
        for src, tgt, edge_data in G.edges(node_id, data=True):
            neighbor = tgt if src == node_id else src
            target_name = G.nodes[neighbor].get("entity_id", str(neighbor)) if neighbor in G.nodes else str(neighbor)
            rel_desc = edge_data.get("relation", "") or edge_data.get("description", "")
            relations.append(f"→ [{edge_data.get('relation', 'related')}] {target_name}: {str(rel_desc)[:80]}")

        content = f"{entity_name}: {str(description)[:200]}"
        if relations:
            content += "\n" + "\n".join(relations[:5])

        if entity_name not in seen:
            seen.add(entity_name)
            degree = G.degree(node_id)
            results.append(SearchResult(
                doc_id=f"entity_{node_id}",
                content=content[:500],
                score=float(degree) / max(G.number_of_nodes(), 1),
                source="kg"
            ))

    results.sort(key=lambda x: x.score, reverse=True)
    return results[:top_k]


# ── 3. FTS5 키워드 검색 ──
def build_fts5_index() -> int:
    """LightRAG 청크 → SQLite FTS5 인덱스 구축"""
    config = get_config()
    workspace = config.paths.resolved("lightrag_workspace")
    fts5_db = workspace / "fts5_index.db"
    chunks_path = workspace / "vdb_chunks.json"

    if not chunks_path.exists():
        return 0

    conn = sqlite3.connect(str(fts5_db))
    conn.execute("DROP TABLE IF EXISTS chunks")
    conn.execute("""
        CREATE VIRTUAL TABLE chunks USING fts5(
            doc_id,
            content,
            tokenize='unicode61'
        )
    """)

    with open(chunks_path) as f:
        vdb = json.load(f)

    chunks_data = vdb.get("data", [])
    if not chunks_data:
        conn.close()
        return 0

    count = 0
    for chunk_info in chunks_data:
        chunk_id = chunk_info.get("__id__", f"chunk_{count}")
        content = chunk_info.get("content", "")
        if isinstance(content, dict):
            content = json.dumps(content, ensure_ascii=False)
        content = str(content)
        if content:
            conn.execute("INSERT INTO chunks VALUES (?, ?)", (f"chunk_{chunk_id}", content))
            count += 1

    conn.commit()
    conn.close()
    return count


def keyword_search(query: str, top_k: int = 10) -> list[SearchResult]:
    """FTS5 키워드 정확 매칭 검색"""
    config = get_config()
    workspace = config.paths.resolved("lightrag_workspace")
    fts5_db = workspace / "fts5_index.db"

    if not fts5_db.exists():
        return []

    conn = sqlite3.connect(str(fts5_db))
    tokens = query.replace("'", " ").split()
    fts_query = " ".join(f'"{t}"' if len(t) > 1 else t for t in tokens[:5])

    try:
        rows = conn.execute("""
            SELECT doc_id, content, rank
            FROM chunks
            WHERE chunks MATCH ?
            ORDER BY rank
            LIMIT ?
        """, (fts_query, top_k)).fetchall()
    except sqlite3.OperationalError:
        rows = []

    conn.close()

    results = []
    for doc_id, content, rank in rows:
        results.append(SearchResult(
            doc_id=doc_id,
            content=str(content)[:500],
            score=1.0 / (1 + abs(rank)),
            source="keyword"
        ))

    return results


# ── 4. RRF 병합 ──
def rrf_merge(ranked_lists: list[list[SearchResult]], k: int = 60) -> list[SearchResult]:
    """Reciprocal Rank Fusion으로 여러 순위 리스트 병합"""
    scores = {}
    for results in ranked_lists:
        for rank, result in enumerate(results, start=1):
            if result.doc_id not in scores:
                scores[result.doc_id] = (0.0, result)
            score, res = scores[result.doc_id]
            score += 1.0 / (k + rank)
            scores[result.doc_id] = (score, res)

    merged = [(s, r) for s, r in scores.values()]
    merged.sort(key=lambda x: x[0], reverse=True)

    for i, (score, res) in enumerate(merged):
        res.score = score

    return [res for _, res in merged]


# ── 5. LLM 키워드 추출 + 응답 생성 ──
async def extract_keywords(query: str) -> list[str]:
    """GLM-5.1-Instant로 질문에서 키워드/엔티티 추출"""
    config = get_config()
    api_key, api_base = load_llm_credentials()

    resp = httpx.post(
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
        timeout=30,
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

    resp = httpx.post(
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
        timeout=120,
    )
    if resp.status_code != 200:
        return f"응답 생성 에러: {resp.status_code}"
    return resp.json()["choices"][0]["message"]["content"]


# ── 6. 전체 파이프라인 ──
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
    import asyncio
    vector_task = asyncio.create_task(vector_search(query, top_k=top_k))
    kg_results = graph_search(keywords, max_hops=config.query.graph_hops, top_k=top_k)
    kw_results = keyword_search(" ".join(keywords), top_k=top_k)
    vector_results = await vector_task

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
    import asyncio
    asyncio.run(main())
