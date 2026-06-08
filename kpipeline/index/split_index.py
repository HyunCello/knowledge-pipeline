#!/Users/yuhyun/.hermes/hermes-agent/venv/bin/python
"""
Split된 장 파일 인덱싱 (fork 분리 + GLM-5.1-Instant + gleaning=1)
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
MODEL_LLM = "GLM-5.1-Instant"  # ← 변경
MODEL_EMBED = "KURE-v1"
SPLIT_DIR = "/tmp/wikidocs_split"
LOG_FILE = "/tmp/lightrag_split_index.log"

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
    log("Split 장 파일 인덱싱 시작 (GLM-5.1-Instant + gleaning=1)")
    log("=" * 60)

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
        entity_extract_max_gleaning=1,  # ← 2에서 1로 변경
        top_k=20,
    )

    await rag.initialize_storages()
    log("LightRAG 스토리지 초기화 완료")

    # Split된 파일 목록 (정렬)
    files = sorted(glob.glob(f"{SPLIT_DIR}/*.txt"))
    log(f"장 파일 수: {len(files)}")

    indexed = 0
    errors = 0
    skipped = 0
    
    for i, filepath in enumerate(files):
        fname = os.path.basename(filepath)
        try:
            with open(filepath, "r", encoding="utf-8") as f:
                content = f.read()
            
            if len(content) < 30:
                skipped += 1
                log(f"[{i+1}/{len(files)}] 스킵 (너무 짧음): {fname}")
                continue

            log(f"[{i+1}/{len(files)}] 인덱싱: {fname} ({len(content):,} 자)")
            await rag.ainsert(content)
            indexed += 1
            log(f"  ✅ 완료 (누적: {indexed})")
        except Exception as e:
            errors += 1
            log(f"  ❌ 에러: {e}")

    # 결과 리포트
    import networkx as nx
    graph_path = os.path.join(WORKING_DIR, "graph_chunk_entity_relation.graphml")
    if os.path.exists(graph_path):
        G = nx.read_graphml(graph_path)
        log(f"\n{'='*60}")
        log("최종 그래프 통계")
        log(f"{'='*60}")
        log(f"노드: {G.number_of_nodes()}")
        log(f"엣지: {G.number_of_edges()}")

    log(f"\n인덱싱 완료: {indexed}개 성공, {skipped}개 스킵, {errors}개 에러")
    log("Split 장 파일 인덱싱 종료!")

if __name__ == "__main__":
    asyncio.run(main())
