"""
Split된 장 파일 인덱싱 — fork 분리 + 설정 가능한 모델/gleaning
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

logger = logging.getLogger("hyuncello_kg.index.split")


def log(msg: str, log_file: str | None = None):
    ts = datetime.now().strftime("%H:%M:%S")
    line = f"[{ts}] {msg}"
    print(line, flush=True)
    if log_file:
        with open(log_file, "a") as f:
            f.write(line + "\n")


async def run_split_index(
    working_dir: str | None = None,
    split_dir: str | None = None,
    model_llm: str | None = None,
    log_file: str | None = None,
    min_content_length: int = 30,
) -> dict:
    """
    Split 장 파일 인덱싱 실행

    Args:
        working_dir: LightRAG 워크스페이스 경로 (None이면 config)
        split_dir: 분할된 장 파일 디렉토리 (None이면 /tmp/wikidocs_split)
        model_llm: LLM 모델명 (None이면 config.models.llm_fast)
        log_file: 로그 파일 경로 (None이면 /tmp/lightrag_split_index.log)
        min_content_length: 최소 콘텐츠 길이 (이하 스킵)

    Returns:
        {"indexed": int, "skipped": int, "errors": int,
         "graph_nodes": int, "graph_edges": int}
    """
    config = get_config()

    # 설정값 해석
    WORKING_DIR = working_dir or str(config.paths.resolved("lightrag_workspace"))
    SPLIT_DIR = split_dir or "/tmp/wikidocs_split"
    MODEL_LLM = model_llm or config.models.llm_fast
    LOG_FILE = log_file or "/tmp/lightrag_split_index.log"

    def _log(msg):
        log(msg, LOG_FILE)

    _log("=" * 60)
    _log(f"Split 장 파일 인덱싱 시작 ({MODEL_LLM} + gleaning={config.lightrag.entity_extract_max_gleaning})")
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

    # Split된 파일 목록
    files = sorted(glob.glob(f"{SPLIT_DIR}/*.txt"))
    _log(f"장 파일 수: {len(files)}")

    indexed = 0
    errors = 0
    skipped = 0

    for i, filepath in enumerate(files):
        fname = os.path.basename(filepath)
        try:
            with open(filepath, "r", encoding="utf-8") as f:
                content = f.read()

            if len(content) < min_content_length:
                skipped += 1
                _log(f"[{i+1}/{len(files)}] 스킵 (너무 짧음): {fname}")
                continue

            _log(f"[{i+1}/{len(files)}] 인덱싱: {fname} ({len(content):,} 자)")
            await rag.ainsert(content)
            indexed += 1
            _log(f"  ✅ 완료 (누적: {indexed})")
        except Exception as e:
            errors += 1
            _log(f"  ❌ 에러: {e}")

    # 결과 리포트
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

    _log(f"\n인덱싱 완료: {indexed}개 성공, {skipped}개 스킵, {errors}개 에러")

    # ── B: 신규 엔티티 → 키워드 자동 등록 ──
    try:
        new_entities = register_new_entities(WORKING_DIR, prev_node_count)
        if new_entities:
            _log(f"🔑 신규 엔티티 키워드 자동 등록: {len(new_entities)}개 → {new_entities[:10]}")
        else:
            _log("🔑 신규 엔티티 키워드 등록: 없음")
    except Exception as e:
        _log(f"⚠️ 키워드 자동 등록 에러 (무시): {e}")

    _log("Split 장 파일 인덱싱 종료!")

    return {
        "indexed": indexed,
        "skipped": skipped,
        "errors": errors,
        "graph_nodes": graph_nodes,
        "graph_edges": graph_edges,
    }


if __name__ == "__main__":
    asyncio.run(run_split_index())
