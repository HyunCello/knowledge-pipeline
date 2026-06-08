"""
전체 인덱싱 스크립트 — wiki 103개 .md + 책 2권
백그라운드 실행용 (2~4시간 예상)
"""
import os
import asyncio
import yaml
import glob
import json
import httpx
import numpy as np
from datetime import datetime

# ── 설정 ──
WORKING_DIR = os.path.expanduser("~/.hermes/lightrag_workspace")
API_BASE = "https://llm.arobot4all.dev/v1"
MODEL_LLM = "GLM-5.1"
MODEL_EMBED = "KURE-v1"
VAULT = "/Users/yuhyun/Library/Mobile Documents/iCloud~md~obsidian/Documents/HyunCello/HyunCello_WIKI"
LOG_FILE = "/tmp/lightrag_full_index.log"

# API 키
api_key = None
with open(os.path.expanduser("~/.hermes/.env")) as f:
    for line in f:
        line = line.strip()
        if "arobot" in line.lower() or line.startswith("OPENAI_API_KEY"):
            k, v = line.split("=", 1)
            api_key = v.strip().strip('"').strip("'")
            break
if not api_key:
    with open(os.path.expanduser("~/.hermes/config.yaml")) as f:
        c = yaml.safe_load(f)
    for name, cfg in c.get("providers", {}).items():
        if isinstance(cfg, dict) and "api_key" in cfg:
            api_key = cfg["api_key"]
            break

os.environ["OPENAI_API_KEY"] = api_key
os.environ["OPENAI_BASE_URL"] = API_BASE

http_client = httpx.Client(timeout=180)

def log(msg):
    ts = datetime.now().strftime("%H:%M:%S")
    line = f"[{ts}] {msg}"
    print(line, flush=True)
    with open(LOG_FILE, "a") as f:
        f.write(line + "\n")

async def llm_model_func(prompt, system_prompt=None, history_messages=[], **kwargs) -> str:
    messages = []
    if system_prompt:
        messages.append({"role": "system", "content": system_prompt})
    for msg in history_messages:
        messages.append(msg)
    messages.append({"role": "user", "content": prompt})
    resp = http_client.post(
        f"{API_BASE}/chat/completions",
        headers={"Authorization": f"Bearer {api_key}", "Content-Type": "application/json"},
        json={"model": MODEL_LLM, "messages": messages,
              "temperature": kwargs.get("temperature", 0.0),
              "max_tokens": kwargs.get("max_tokens", 2048)}
    )
    if resp.status_code != 200:
        raise Exception(f"LLM API error: {resp.status_code} {resp.text[:200]}")
    return resp.json()["choices"][0]["message"]["content"]

async def embedding_func(texts: list[str]) -> np.ndarray:
    resp = http_client.post(
        f"{API_BASE}/embeddings",
        headers={"Authorization": f"Bearer {api_key}", "Content-Type": "application/json"},
        json={"model": MODEL_EMBED, "input": texts}
    )
    if resp.status_code != 200:
        raise Exception(f"Embedding API error: {resp.status_code} {resp.text[:200]}")
    return np.array([item["embedding"] for item in resp.json()["data"]], dtype=np.float32)

from lightrag import LightRAG, QueryParam
from lightrag.utils import EmbeddingFunc

async def main():
    log("=" * 60)
    log("전체 인덱싱 시작")
    log("=" * 60)

    # 기존 워크스페이스 사용 (파일럿 결과 유지)
    rag = LightRAG(
        working_dir=WORKING_DIR,
        llm_model_func=llm_model_func,
        embedding_func=EmbeddingFunc(
            embedding_dim=1024,
            max_token_size=8192,
            func=embedding_func,
        ),
        graph_storage="NetworkXStorage",
        chunk_token_size=900,
        chunk_overlap_token_size=100,
        entity_extraction_use_json=True,
        entity_extract_max_gleaning=2,
        top_k=20,
    )

    await rag.initialize_storages()
    log("LightRAG 스토리지 초기화 완료")

    # ── 1. Wiki .md 파일 인덱싱 ──
    md_files = sorted(glob.glob(f"{VAULT}/**/*.md", recursive=True))
    # 파일럿에서 이미 인덱싱한 3개 파일은 스킵 (doc_status에 기록됨)
    log(f"Wiki 파일 수: {len(md_files)}")

    indexed = 0
    skipped = 0
    errors = 0
    for i, md_file in enumerate(md_files):
        try:
            with open(md_file, "r", encoding="utf-8") as f:
                content = f.read()
            if len(content) < 50:
                skipped += 1
                continue

            rel_path = os.path.relpath(md_file, VAULT)
            log(f"[{i+1}/{len(md_files)}] 인덱싱: {rel_path} ({len(content):,} 자)")
            await rag.ainsert(content)
            indexed += 1
            log(f"  ✅ 완료 (누적: {indexed})")
        except Exception as e:
            errors += 1
            log(f"  ❌ 에러: {e}")

    log(f"\nWiki 인덱싱 완료: {indexed}개 성공, {skipped}개 스킵, {errors}개 에러")

    # ── 2. 책 2권 인덱싱 ──
    books = [
        ("/tmp/wikidocs_full_book.txt", "book_19686"),
        ("/tmp/wikidocs2_full_book.txt", "book_19414"),
    ]

    for book_path, book_name in books:
        if not os.path.exists(book_path):
            log(f"❌ 책 파일 없음: {book_path}")
            continue
        with open(book_path, "r", encoding="utf-8") as f:
            content = f.read()
        log(f"\n책 인덱싱: {book_name} ({len(content):,} 자)")
        try:
            await rag.ainsert(content)
            log(f"  ✅ 완료")
        except Exception as e:
            log(f"  ❌ 에러: {e}")

    # ── 3. 결과 리포트 ──
    import networkx as nx
    graph_path = os.path.join(WORKING_DIR, "graph_chunk_entity_relation.graphml")
    if os.path.exists(graph_path):
        G = nx.read_graphml(graph_path)
        log(f"\n{'='*60}")
        log("최종 그래프 통계")
        log(f"{'='*60}")
        log(f"노드: {G.number_of_nodes()}")
        log(f"엣지: {G.number_of_edges()}")

    # 워크스페이스 파일 크기
    total_size = 0
    for f in os.listdir(WORKING_DIR):
        fpath = os.path.join(WORKING_DIR, f)
        if os.path.isfile(fpath):
            size = os.path.getsize(fpath)
            total_size += size
            log(f"  {f}: {size:,} 바이트")
    log(f"총 크기: {total_size:,} 바이트 ({total_size/1024/1024:.1f} MB)")
    log("전체 인덱싱 완료!")

if __name__ == "__main__":
    asyncio.run(main())
