"""
Notion 페이지 → LightRAG ainsert 인덱서 (뼈대)
수집 완료 후 활성화 예정. 현재는 구조만 갖춤.

구조: slack_index.py 패턴 기반
- 중복 선필터링 (content_hash)
- 인덱싱 전/후 노드 수 추적 → 신규 엔티티 키워드 자동 등록
"""
import os
import json
import hashlib
import asyncio
import logging
from datetime import datetime

from ..common.config import get_config
from ..common.llm import llm_model_func, make_embedding_func
from ..common.keyword_extractor import register_new_entities

from lightrag import LightRAG

logger = logging.getLogger("hyuncello_kg.index.notion")

_log_file: str | None = None


def _log(msg: str):
    ts = datetime.now().strftime("%H:%M:%S")
    line = f"[{ts}] {msg}"
    print(line, flush=True)
    if _log_file:
        with open(_log_file, "a") as f:
            f.write(line + "\n")


def _compute_content_hash(content: str) -> str:
    return hashlib.md5(content.encode("utf-8")).hexdigest()


def _load_processed_hashes(working_dir: str) -> set[str]:
    status_path = os.path.join(working_dir, "kv_store_doc_status.json")
    if not os.path.exists(status_path):
        return set()
    try:
        with open(status_path, "r", encoding="utf-8") as f:
            doc_status = json.load(f)
    except (json.JSONDecodeError, OSError):
        return set()

    hashes: set[str] = set()
    for _doc_id, doc_info in doc_status.items():
        if isinstance(doc_info, dict) and doc_info.get("status") == "processed":
            h = doc_info.get("content_hash") or doc_info.get("content_idx")
            if h:
                hashes.add(h)
    return hashes


async def run_notion_index():
    """
    Notion 페이지 → KG 인덱싱

    TODO: 수집 파이프라인 완성 후 활성화
    현재는 인덱싱 대상(MD)이 없으므로 즉시 반환
    """
    global _log_file
    config = get_config()
    WORKING_DIR = config.paths.resolved("lightrag_workspace")

    # 로그 파일 설정
    _log_file = os.path.join(WORKING_DIR, "notion_index.log")

    _log("=" * 60)
    _log("Notion 페이지 인덱싱 (뼈대 — 수집 미완료, 스킵)")
    _log("=" * 60)

    # TODO: 수집 완료 후 아래 주석 해제
    # source_dir = os.path.join(config.paths.obsidian_vault, "wiki", "sources", "notion")
    # if not os.path.isdir(source_dir):
    #     _log(f"소스 디렉토리 없음: {source_dir}")
    #     return {"indexed": 0, "skipped": 0, "errors": 0}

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

    # TODO: LightRAG 인스턴스 + ainsert 루프 (slack_index.py 참고)
    # TODO: 인덱싱 후 register_new_entities(WORKING_DIR, prev_node_count) 호출

    _log("Notion 인덱서 뼈대 로드 완료 (실제 인덱싱은 수집 후 활성화)")

    return {
        "indexed": 0,
        "skipped": 0,
        "errors": 0,
        "graph_nodes": prev_node_count,
        "note": "skeleton — activate after Notion collection is complete",
    }
