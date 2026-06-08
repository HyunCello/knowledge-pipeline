"""
FTS5 키워드 검색 — KG²RAG
SQLite FTS5 전문검색

Critical 버그 수정:
- sqlite3.connect 후 예외 시 conn.close() 미호출 → with 구문 사용
"""
import sqlite3
from ..common.config import get_config
from .types import SearchResult


def build_fts5_index() -> int:
    """LightRAG 청크 → SQLite FTS5 인덱스 구축"""
    config = get_config()
    workspace = config.paths.resolved("lightrag_workspace")
    fts5_db = workspace / "fts5_index.db"
    chunks_path = workspace / "vdb_chunks.json"

    if not chunks_path.exists():
        return 0

    import json
    with open(chunks_path) as f:
        vdb = json.load(f)

    chunks_data = vdb.get("data", [])
    if not chunks_data:
        return 0

    with sqlite3.connect(str(fts5_db)) as conn:
        conn.execute("DROP TABLE IF EXISTS chunks")
        conn.execute("""
            CREATE VIRTUAL TABLE chunks USING fts5(
                doc_id,
                content,
                tokenize='unicode61'
            )
        """)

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

    return count


def keyword_search(query: str, top_k: int = 10) -> list[SearchResult]:
    """FTS5 키워드 정확 매칭 검색"""
    config = get_config()
    workspace = config.paths.resolved("lightrag_workspace")
    fts5_db = workspace / "fts5_index.db"

    if not fts5_db.exists():
        return []

    tokens = query.replace("'", " ").split()
    fts_query = " ".join(f'"{t}"' if len(t) > 1 else t for t in tokens[:5])

    results = []
    with sqlite3.connect(str(fts5_db)) as conn:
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

    for doc_id, content, rank in rows:
        results.append(SearchResult(
            doc_id=doc_id,
            content=str(content)[:500],
            score=1.0 / (1 + abs(rank)),
            source="keyword"
        ))

    return results
