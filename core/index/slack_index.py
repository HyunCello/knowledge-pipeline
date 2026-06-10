"""
Slack MD → LightRAG ainsert 인덱서
Obsidian vault wiki/sources/slack/ 의 MD 파일을 KG에 삽입
common 모듈 기반 (하드코딩 없음, config에서 설정 읽기)

성능 개선:
1. 중복 선필터링 — ainsert 전 content_hash로 이미 인덱싱된 문서 제외
2. 배치 병렬화 — asyncio.Semaphore 기반 문서 레벨 병렬 처리
"""
import os
import glob
import json
import hashlib
import asyncio
import logging
from datetime import datetime

from ..common.config import get_config
from ..common.llm import llm_model_func, make_embedding_func
from ..common.keyword_extractor import register_new_entities

from lightrag import LightRAG

logger = logging.getLogger("hyuncello_kg.index.slack")


def log(msg: str, log_file: str | None = None):
    ts = datetime.now().strftime("%H:%M:%S")
    line = f"[{ts}] {msg}"
    print(line, flush=True)
    if log_file:
        with open(log_file, "a") as f:
            f.write(line + "\n")


def _compute_content_hash(content: str) -> str:
    """콘텐츠의 MD5 해시 계산 (LightRAG doc_status 키와 동일 포맷)"""
    return hashlib.md5(content.encode("utf-8")).hexdigest()


def _load_processed_hashes(working_dir: str) -> set[str]:
    """
    workspace/kv_store_doc_status.json에서 이미 processed 상태인
    문서의 content_hash 집합을 로드하여 반환.
    ainsert 전에 이 집합으로 중복 선필터링.
    """
    status_path = os.path.join(working_dir, "kv_store_doc_status.json")
    if not os.path.exists(status_path):
        return set()

    try:
        with open(status_path, "r", encoding="utf-8") as f:
            doc_status = json.load(f)
    except (json.JSONDecodeError, OSError) as e:
        logger.warning("doc_status 로드 실패, 중복 필터링 생략: %s", e)
        return set()

    processed_hashes: set[str] = set()
    for _doc_id, doc_info in doc_status.items():
        if not isinstance(doc_info, dict):
            continue
        # processed 상태인 문서만 hash 수집 (failed는 재시도 대상이므로 포함하지 않음)
        if doc_info.get("status") == "processed":
            content_hash = doc_info.get("content_hash")
            if content_hash:
                processed_hashes.add(content_hash)

    return processed_hashes


async def run_slack_index(
    working_dir: str | None = None,
    slack_dir: str | None = None,
    model_llm: str | None = None,
    log_file: str | None = None,
    min_content_length: int = 30,
    batch_size: int = 50,
    max_concurrency: int = 6,
    dedup: bool = True,
) -> dict:
    """
    Slack MD 파일 인덱싱 실행

    Args:
        working_dir: LightRAG 워크스페이스 경로 (None이면 config)
        slack_dir: Slack MD 디렉토리 (None이면 vault/wiki/sources/slack)
        model_llm: LLM 모델명 (None이면 config.models.llm_fast)
        log_file: 로그 파일 경로 (None이면 /tmp/lightrag_slack_index.log)
        min_content_length: 최소 콘텐츠 길이 (이하 스킵)
        batch_size: 배치 크기 (로그 주기)
        max_concurrency: 문서 레벨 최대 동시성 (semaphore)
        dedup: 중복 선필터링 활성화 (content_hash 기반)

    Returns:
        {"indexed": int, "skipped": int, "errors": int, "dedup_skipped": int,
         "graph_nodes": int, "graph_edges": int}
    """
    config = get_config()

    # 설정값 해석
    WORKING_DIR = working_dir or str(config.paths.resolved("lightrag_workspace"))
    vault_dir = str(config.paths.resolved("vault"))
    SLACK_DIR = slack_dir or os.path.join(vault_dir, "wiki", "sources", "slack")
    MODEL_LLM = model_llm or config.models.llm_fast
    LOG_FILE = log_file or "/tmp/lightrag_slack_index.log"

    def _log(msg):
        log(msg, LOG_FILE)

    _log("=" * 60)
    _log(f"Slack MD 인덱싱 시작 ({MODEL_LLM})")
    _log(f"Slack 디렉토리: {SLACK_DIR}")
    _log(f"병렬 동시성: {max_concurrency}, 중복 필터링: {dedup}")
    _log("=" * 60)

    # ── 중복 선필터링: 기존 processed 문서의 content_hash 로드 ──
    processed_hashes: set[str] = set()
    if dedup:
        processed_hashes = _load_processed_hashes(WORKING_DIR)
        _log(f"기존 인덱싱 문서 hash 수: {len(processed_hashes)}")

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

    # Slack MD 파일 목록
    md_files = sorted(glob.glob(f"{SLACK_DIR}/**/*.md", recursive=True))
    _log(f"Slack MD 파일 수: {len(md_files)}")

    # ── 전처리: 파일 읽기 + 필터링 ──
    # 중복 필터링은 파일 읽기 단계에서 수행 (ainsert 전 hash 비교)
    tasks_to_index: list[tuple[str, str, str]] = []  # (rel_path, content, content_hash)
    skipped = 0
    dedup_skipped = 0

    for filepath in md_files:
        rel_path = os.path.relpath(filepath, SLACK_DIR)
        try:
            with open(filepath, "r", encoding="utf-8") as f:
                content = f.read()
        except Exception as e:
            _log(f"  ❌ 파일 읽기 에러 [{rel_path}]: {e}")
            continue

        if len(content) < min_content_length:
            skipped += 1
            continue

        # 중복 선필터링: content_hash가 이미 processed 집합에 있으면 스킵
        if dedup:
            content_hash = _compute_content_hash(content)
            if content_hash in processed_hashes:
                dedup_skipped += 1
                continue
            tasks_to_index.append((rel_path, content, content_hash))
        else:
            # dedup 비활성화 시 hash 없이 추가
            tasks_to_index.append((rel_path, content, ""))

    _log(f"전처리 완료: {len(tasks_to_index)}개 인덱싱 대상, {skipped}개 내용부족 스킵, {dedup_skipped}개 중복 스킵")

    # ── 배치 병렬화: semaphore 기반 문서 레벨 병렬 처리 ──
    indexed = 0
    errors = 0
    index_lock = asyncio.Lock()  # indexed/errors 카운터 보호
    semaphore = asyncio.Semaphore(max_concurrency)

    async def _index_single(idx: int, rel_path: str, content: str, content_hash: str):
        """단일 문서 인덱싱 (semaphore로 동시성 제한)"""
        nonlocal indexed, errors
        async with semaphore:
            try:
                _log(f"[{idx}/{len(tasks_to_index)}] 인덱싱 시작: {rel_path} ({len(content):,} 자)")
                await rag.ainsert(content)
                async with index_lock:
                    indexed += 1
                    if indexed % batch_size == 0:
                        _log(f"  📊 배치 {indexed // batch_size} 완료 (누적: {indexed})")
                    else:
                        _log(f"  ✅ 완료: {rel_path} (누적: {indexed})")
            except Exception as e:
                async with index_lock:
                    errors += 1
                _log(f"  ❌ 에러 [{rel_path}]: {e}")

    # 모든 문서를 병렬로 인덱싱 (semaphore가 동시성 제한)
    _log(f"문서 레벨 병렬 인덱싱 시작 (최대 {max_concurrency}개 동시)")
    await asyncio.gather(
        *[_index_single(i + 1, rel_path, content, ch) for i, (rel_path, content, ch) in enumerate(tasks_to_index)]
    )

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

    _log(f"\n인덱싱 완료: {indexed}개 성공, {skipped}개 내용부족 스킵, {dedup_skipped}개 중복 스킵, {errors}개 에러")

    # ── B: 신규 엔티티 → 키워드 자동 등록 ──
    try:
        new_entities = register_new_entities(WORKING_DIR, prev_node_count)
        if new_entities:
            _log(f"🔑 신규 엔티티 키워드 자동 등록: {len(new_entities)}개 → {new_entities[:10]}")
        else:
            _log("🔑 신규 엔티티 키워드 등록: 없음 (모두 기존 사전에 존재)")
    except Exception as e:
        _log(f"⚠️ 키워드 자동 등록 에러 (무시): {e}")

    _log("Slack MD 인덱싱 종료!")

    return {
        "indexed": indexed,
        "skipped": skipped,
        "dedup_skipped": dedup_skipped,
        "errors": errors,
        "graph_nodes": graph_nodes,
        "graph_edges": graph_edges,
    }


if __name__ == "__main__":
    asyncio.run(run_slack_index())
