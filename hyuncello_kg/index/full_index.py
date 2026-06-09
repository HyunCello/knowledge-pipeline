"""
전체 인덱싱 — Wiki .md + 책 파일을 LightRAG에 인덱싱
common 모듈 기반 (하드코딩 없음, config.yaml에서 설정 읽기)
"""
import os
import glob
import asyncio
import logging
from datetime import datetime

from ..common.config import get_config
from ..common.llm import llm_model_func, make_embedding_func
from ..common.keyword_extractor import register_new_entities

from lightrag import LightRAG

logger = logging.getLogger("hyuncello_kg.index.full")


def log(msg: str, log_file: str | None = None):
    ts = datetime.now().strftime("%H:%M:%S")
    line = f"[{ts}] {msg}"
    print(line, flush=True)
    if log_file:
        with open(log_file, "a") as f:
            f.write(line + "\n")


async def run_full_index(
    working_dir: str | None = None,
    vault_dir: str | None = None,
    model_llm: str | None = None,
    log_file: str | None = None,
    book_paths: list[tuple[str, str]] | None = None,
    min_content_length: int = 50,
) -> dict:
    """
    전체 인덱싱 실행

    Args:
        working_dir: LightRAG 워크스페이스 경로 (None이면 config)
        vault_dir: Obsidian Vault 경로 (None이면 config)
        model_llm: LLM 모델명 (None이면 config)
        log_file: 로그 파일 경로 (None이면 /tmp/lightrag_full_index.log)
        book_paths: 책 파일 [(path, name), ...] (None이면 기본값)
        min_content_length: 최소 콘텐츠 길이 (이하 스킵)

    Returns:
        {"wiki_indexed": int, "wiki_skipped": int, "wiki_errors": int,
         "book_indexed": int, "book_errors": int, "graph_nodes": int, "graph_edges": int}
    """
    config = get_config()

    # 설정값 해석
    WORKING_DIR = working_dir or str(config.paths.resolved("lightrag_workspace"))
    VAULT = vault_dir or str(config.paths.resolved("vault"))
    MODEL_LLM = model_llm or config.models.llm
    LOG_FILE = log_file or "/tmp/lightrag_full_index.log"

    if book_paths is None:
        book_paths = [
            ("/tmp/wikidocs_full_book.txt", "book_19686"),
            ("/tmp/wikidocs2_full_book.txt", "book_19414"),
        ]

    def _log(msg):
        log(msg, LOG_FILE)

    _log("=" * 60)
    _log("전체 인덱싱 시작")
    _log("=" * 60)

    # ── 인덱싱 전 노드 수 기록 ──
    prev_node_count = 0
    try:
        import networkx as nx
        graph_path = os.path.join(WORKING_DIR, "graph_chunk_entity_relation.graphml")
        if os.path.exists(graph_path):
            G_pre = nx.read_graphml(graph_path)
            prev_node_count = G_pre.number_of_nodes()
    except Exception:
        pass
    _log(f"인덱싱 전 노드 수: {prev_node_count}")

    # LightRAG 인스턴스
    rag = LightRAG(
        working_dir=WORKING_DIR,
        llm_model_func=llm_model_func,
        embedding_func=make_embedding_func(),
        graph_storage=config.lightrag.graph_storage,
        chunk_token_size=config.lightrag.chunk_token_size,
        chunk_overlap_token_size=config.lightrag.chunk_overlap_token_size,
        entity_extraction_use_json=config.lightrag.entity_extraction_use_json,
        entity_extract_max_gleaning=config.lightrag.entity_extract_max_gleaning,
        top_k=config.lightrag.top_k,
    )

    await rag.initialize_storages()
    _log("LightRAG 스토리지 초기화 완료")

    # ── 1. Wiki .md 파일 인덱싱 ──
    md_files = sorted(glob.glob(f"{VAULT}/**/*.md", recursive=True))
    _log(f"Wiki 파일 수: {len(md_files)}")

    wiki_indexed = 0
    wiki_skipped = 0
    wiki_errors = 0
    for i, md_file in enumerate(md_files):
        try:
            with open(md_file, "r", encoding="utf-8") as f:
                content = f.read()
            if len(content) < min_content_length:
                wiki_skipped += 1
                continue

            rel_path = os.path.relpath(md_file, VAULT)
            _log(f"[{i+1}/{len(md_files)}] 인덱싱: {rel_path} ({len(content):,} 자)")
            await rag.ainsert(content)
            wiki_indexed += 1
            _log(f"  ✅ 완료 (누적: {wiki_indexed})")
        except Exception as e:
            wiki_errors += 1
            _log(f"  ❌ 에러: {e}")

    _log(f"\nWiki 인덱싱 완료: {wiki_indexed}개 성공, {wiki_skipped}개 스킵, {wiki_errors}개 에러")

    # ── 2. 책 인덱싱 ──
    book_indexed = 0
    book_errors = 0
    for book_path, book_name in book_paths:
        if not os.path.exists(book_path):
            _log(f"❌ 책 파일 없음: {book_path}")
            continue
        with open(book_path, "r", encoding="utf-8") as f:
            content = f.read()
        _log(f"\n책 인덱싱: {book_name} ({len(content):,} 자)")
        try:
            await rag.ainsert(content)
            book_indexed += 1
            _log("  ✅ 완료")
        except Exception as e:
            book_errors += 1
            _log(f"  ❌ 에러: {e}")

    # ── 3. 결과 리포트 ──
    graph_nodes = 0
    graph_edges = 0
    import networkx as nx
    graph_path = os.path.join(WORKING_DIR, "graph_chunk_entity_relation.graphml")
    if os.path.exists(graph_path):
        G = nx.read_graphml(graph_path)
        graph_nodes = G.number_of_nodes()
        graph_edges = G.number_of_edges()
        _log(f"\n{'='*60}")
        _log("최종 그래프 통계")
        _log(f"{'='*60}")
        _log(f"노드: {graph_nodes}")
        _log(f"엣지: {graph_edges}")

    # 워크스페이스 파일 크기
    total_size = 0
    for f in os.listdir(WORKING_DIR):
        fpath = os.path.join(WORKING_DIR, f)
        if os.path.isfile(fpath):
            size = os.path.getsize(fpath)
            total_size += size
            _log(f"  {f}: {size:,} 바이트")
    _log(f"총 크기: {total_size:,} 바이트 ({total_size/1024/1024:.1f} MB)")

    # ── B: 신규 엔티티 → 키워드 자동 등록 ──
    try:
        new_entities = register_new_entities(WORKING_DIR, prev_node_count)
        if new_entities:
            _log(f"🔑 신규 엔티티 키워드 자동 등록: {len(new_entities)}개 → {new_entities[:10]}")
        else:
            _log("🔑 신규 엔티티 키워드 등록: 없음")
    except Exception as e:
        _log(f"⚠️ 키워드 자동 등록 에러 (무시): {e}")

    _log("전체 인덱싱 완료!")

    return {
        "wiki_indexed": wiki_indexed,
        "wiki_skipped": wiki_skipped,
        "wiki_errors": wiki_errors,
        "book_indexed": book_indexed,
        "book_errors": book_errors,
        "graph_nodes": graph_nodes,
        "graph_edges": graph_edges,
    }


if __name__ == "__main__":
    asyncio.run(run_full_index())
