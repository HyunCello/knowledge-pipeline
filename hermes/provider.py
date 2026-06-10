"""Hyuncello KG MemoryProvider — Knowledge Graph 기반 영속 메모리

아키텍처: Hexagonal + Pipeline + CQRS 하이브리드
- ports/          : Driven Port 인터페이스 (GraphStore, VectorStore, TextStore)
- command.py      : 쓰기 파이프라인 (Collect → Extract → Validate → Persist)
- query_service.py : 읽기 파이프라인 (Refine → Retrieve → Merge → Format)
- event_bus.py     : Write-Behind 큐 (크래시 안전)
- schemas.py       : 툴/설정 스키마
- __init__.py      : MemoryProvider Adapter + _KGClient (GraphStore 구현체)
"""
import json
import logging
import os
import re
import sys
import threading
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from .schemas import get_tool_schemas, get_config_schema
from .sync_turn import (
    extract_entities_mecab,
    extract_entities_llm,
    insert_entities,
)
from .prefetch import PrefetchManager
from .event_bus import EventBus

logger = logging.getLogger("hermes.memory.hyuncello_kg")


# ── Circuit Breaker ──

class _CircuitBreaker:
    """연속 실패 시 쿨다운"""
    def __init__(self, max_failures: int = 5, cooldown_seconds: float = 120.0):
        self._max_failures = max_failures
        self._cooldown = cooldown_seconds
        self._failures = 0
        self._last_failure_time = 0.0
        self._lock = threading.Lock()

    def is_open(self) -> bool:
        with self._lock:
            if self._failures < self._max_failures:
                return False
            import time
            if time.time() - self._last_failure_time > self._cooldown:
                self._failures = 0
                return False
            return True

    def record_success(self):
        with self._lock:
            self._failures = 0

    def record_failure(self):
        import time
        with self._lock:
            self._failures += 1
            self._last_failure_time = time.time()


# ── KG Client (GraphStore 구현체) ──

class _KGClient:
    """hyuncello_kg 래퍼 — lazy init + thread-safe + mtime 자동 리로드
    
    Hexagonal 경계 내부: ports.GraphStore Protocol의 구현체.
    네트워크 호출 없이 로컬 GraphML만 다룸.
    """
    def __init__(self, workspace_path: str | None = None):
        self._workspace = workspace_path
        self._graph = None
        self._graph_path = None
        self._graph_mtime = 0.0
        self._lock = threading.Lock()
        self._triple_query_sync = None

    @property
    def workspace(self) -> Path:
        if self._workspace:
            return Path(self._workspace).expanduser()
        return Path(os.path.expanduser("~/.hermes/plugins/hyuncello_kg/workspace"))

    def get_graph_path(self) -> Path | None:
        ws = self.workspace
        for suffix in ["_clean", ""]:
            p = ws / f"graph_chunk_entity_relation{suffix}.graphml"
            if p.exists():
                return p
        return None

    def _check_mtime_reload(self) -> None:
        gpath = self._graph_path or self.get_graph_path()
        if gpath is None:
            return
        try:
            current_mtime = gpath.stat().st_mtime
            if self._graph_mtime > 0 and current_mtime != self._graph_mtime:
                logger.info(f"KG mtime 변경 감지: {self._graph_mtime:.1f} → {current_mtime:.1f}, 캐시 무효화")
                self._graph = None
                self._graph_path = None
                self._graph_mtime = 0.0
        except OSError:
            pass

    def get_graph(self):
        if self._graph is not None:
            self._check_mtime_reload()
        if self._graph is not None:
            return self._graph
        with self._lock:
            if self._graph is not None:
                return self._graph
            gpath = self.get_graph_path()
            if gpath is None:
                return None
            try:
                import networkx as nx
                self._graph = nx.read_graphml(str(gpath))
                self._graph_path = gpath
                self._graph_mtime = gpath.stat().st_mtime
                logger.info(f"KG 로드: {self._graph.number_of_nodes()}노드 / {self._graph.number_of_edges()}엣지")
            except Exception as e:
                logger.error(f"KG 로드 실패: {e}")
                return None
            return self._graph

    def invalidate(self):
        with self._lock:
            self._graph = None
            self._graph_path = None
            self._graph_mtime = 0.0

    def ensure_triple_query(self) -> bool:
        if self._triple_query_sync is not None:
            return True
        try:
            from ..core.query.triple_query import triple_query_sync
            self._triple_query_sync = triple_query_sync
            return True
        except ImportError as e:
            logger.warning(f"ensure_triple_query: import 실패 — {e}")
            try:
                import importlib
                mod = importlib.import_module("..core.query.triple_query", package=__name__)
                self._triple_query_sync = mod.triple_query_sync
                return True
            except Exception as e2:
                logger.error(f"ensure_triple_query: 2차 실패 — {e2}")
                return False

    def search(self, query: str, top_k: int = 10) -> list[dict]:
        from .prefetch import search_multi
        try:
            if self._triple_query_sync is None:
                if not self.ensure_triple_query():
                    logger.error("KG 검색 실패: triple_query_sync 미초기화")
                    return []
            return search_multi(self, query, top_k=top_k)
        except Exception as e:
            logger.error(f"KG 검색 실패: {e}")
            entities = [q.strip() for q in query.split() if len(q.strip()) >= 2]
            if entities:
                return self.search_graph_direct(entities, top_k=top_k)
            return []

    def _make_query_variants(self, query: str) -> list[str]:
        from .prefetch import make_query_variants
        return make_query_variants(query)

    def search_graph_direct(self, query_entities: list[str], max_hops: int = 1, top_k: int = 10) -> list[dict]:
        G = self.get_graph()
        if G is None or G.number_of_nodes() == 0:
            return []
        matched_nodes = set()
        for node_id, data in G.nodes(data=True):
            node_name = data.get("entity_id", str(node_id)).lower()
            for qe in query_entities:
                if qe.lower() in node_name or node_name in qe.lower():
                    matched_nodes.add(node_id)
        if not matched_nodes:
            return []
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
        results = []
        seen = set()
        for node_id in list(subgraph_nodes)[:top_k * 3]:
            data = G.nodes[node_id]
            entity_name = data.get("entity_id", str(node_id))
            description = data.get("description", "")
            origin = data.get("origin", "unknown")
            confidence = data.get("confidence", 0.0)
            if entity_name not in seen:
                seen.add(entity_name)
                degree = G.degree(node_id)
                results.append({
                    "entity": entity_name,
                    "description": str(description)[:200],
                    "origin": origin,
                    "confidence": confidence,
                    "degree": degree,
                })
        results.sort(key=lambda x: x.get("degree", 0), reverse=True)
        return results[:top_k]

    def insert_entity(self, name: str, entity_type: str, description: str, origin: str = "hermes") -> bool:
        G = self.get_graph()
        if G is None:
            return False
        for n, d in G.nodes(data=True):
            if d.get("entity_id", str(n)) == name:
                existing_desc = d.get("description", "")
                if description and description not in existing_desc:
                    d["description"] = existing_desc + "\n\n" + description if existing_desc else description
                existing_origins = d.get("origins", "[]")
                try:
                    origins_list = json.loads(existing_origins)
                except (json.JSONDecodeError, TypeError):
                    origins_list = [d.get("origin", "unknown")]
                if origin not in origins_list:
                    origins_list.append(origin)
                    d["origins"] = json.dumps(sorted(origins_list), ensure_ascii=False)
                    d["origin"] = origin
                self._invalidate_graph_search_cache()
                return True
        now = datetime.now(timezone.utc)
        G.add_node(name,
                   entity_id=name,
                   entity_type=entity_type,
                   description=description,
                   source_id=f"hermes_{now.strftime('%Y%m%d%H%M%S')}",
                   file_path="hermes_memory",
                   created_at=int(now.timestamp()),
                   origin=origin,
                   origins=json.dumps([origin], ensure_ascii=False),
                   confidence=0.6,
                   confidence_reason="hermes_insert",
                   truncate="")
        logger.info(f"KG 엔티티 삽입: {name} ({entity_type})")
        self._invalidate_graph_search_cache()
        return True

    def _invalidate_graph_search_cache(self) -> None:
        try:
            from ..core.query.graph_search import invalidate_graph_cache
            invalidate_graph_cache()
        except Exception:
            pass

    def find_node_by_entity_id(self, entity_name: str):
        G = self.get_graph()
        if G is None:
            return None
        if G.has_node(entity_name):
            return entity_name
        for n, d in G.nodes(data=True):
            if d.get("entity_id", str(n)) == entity_name:
                return n
        return None

    def insert_relation(self, source: str, target: str, relation: str, description: str = "", origin: str = "hermes") -> bool:
        G = self.get_graph()
        if G is None:
            return False
        src_node = self.find_node_by_entity_id(source)
        tgt_node = self.find_node_by_entity_id(target)
        if src_node is None:
            self.insert_entity(source, "unknown", "", origin)
            src_node = source
        if tgt_node is None:
            self.insert_entity(target, "unknown", "", origin)
            tgt_node = target
        now = datetime.now(timezone.utc)
        if G.has_edge(src_node, tgt_node):
            edge_data = G.edges[src_node, tgt_node]
            existing_desc = edge_data.get("description", "")
            if description and description not in existing_desc:
                edge_data["description"] = existing_desc + "; " + description if existing_desc else description
        else:
            G.add_edge(src_node, tgt_node,
                       weight=1.0,
                       description=description,
                       relation=relation,
                       source_id=f"hermes_{now.strftime('%Y%m%d%H%M%S')}",
                       file_path="hermes_memory",
                       created_at=int(now.timestamp()),
                       origin=origin,
                       confidence=0.5)
        logger.info(f"KG 관계 삽입: {source}({src_node}) →[{relation}] {target}({tgt_node})")
        self._invalidate_graph_search_cache()
        return True

    def factcheck(self, entity_name: str) -> dict | None:
        G = self.get_graph()
        if G is None:
            return None
        n = self.find_node_by_entity_id(entity_name)
        if n is None:
            return None
        d = G.nodes[n]
        relations = []
        for src, tgt, edata in G.edges(n, data=True):
            neighbor = tgt if src == n else src
            neighbor_name = G.nodes[neighbor].get("entity_id", str(neighbor)) if neighbor in G.nodes else str(neighbor)
            relations.append({
                "target": neighbor_name,
                "relation": edata.get("relation", ""),
                "edge_origin": edata.get("origin", "unknown"),
                "edge_confidence": edata.get("confidence", 0.0),
            })
        return {
            "entity": entity_name,
            "type": d.get("entity_type", "unknown"),
            "origin": d.get("origin", "unknown"),
            "origins": d.get("origins", "[]"),
            "confidence": d.get("confidence", 0.0),
            "confidence_reason": d.get("confidence_reason", ""),
            "degree": G.degree(n),
            "source_count": len(d.get("source_id", "").split("<SEP>")) if d.get("source_id") else 0,
            "relations": relations[:10],
        }

    def save(self) -> bool:
        G = self.get_graph()
        gpath = self._graph_path or self.get_graph_path()
        if G is None or gpath is None:
            return False
        try:
            import networkx as nx
            nx.write_graphml(G, str(gpath))
            logger.info(f"KG 저장: {G.number_of_nodes()}노드 / {G.number_of_edges()}엣지 → {gpath}")
            return True
        except Exception as e:
            logger.error(f"KG 저장 실패: {e}")
            return False


# ── MemoryProvider Adapter ──

class HyuncelloKGMemoryProvider:
    """Hermes MemoryProvider — Hyuncello KG 백엔드
    
    Hexagonal 어댑터: Hermes MemoryProvider ABC → 내부 모듈 위임
    - 쓰기: command.py (Extract → Validate → Persist)
    - 읽기: query_service.py (Refine → Retrieve → Merge → Format)
    - 이벤트: event_bus.py (Write-Behind Queue)
    """

    @property
    def name(self) -> str:
        return "hyuncello_kg"

    def is_available(self) -> bool:
        try:
            ws = self._workspace_path()
            for suffix in ["_clean", ""]:
                p = ws / f"graph_chunk_entity_relation{suffix}.graphml"
                if p.exists():
                    return True
            return False
        except Exception:
            return False

    def initialize(self, session_id: str, **kwargs) -> None:
        self._hermes_home = kwargs.get("hermes_home", os.path.expanduser("~/.hermes"))
        self._session_id = session_id
        self._platform = kwargs.get("platform", "cli")
        self._agent_context = kwargs.get("agent_context", "primary")
        self._user_id = kwargs.get("user_id", "")

        # KG 클라이언트
        try:
            self._kg = _KGClient(workspace_path=str(self._workspace_path()))
        except Exception as e:
            logger.warning("HyuncelloKG: _KGClient 생성 실패: %s", e)
            self._kg = _KGClient()
        self._breaker = _CircuitBreaker()

        # PrefetchManager (query_service.py)
        self._prefetch = PrefetchManager(self._kg, self._breaker)

        # 백그라운드 스레드
        self._sync_thread: threading.Thread | None = None
        self._shutdown_flag = False

        # 설정 로드
        try:
            self._load_config()
        except Exception as e:
            logger.warning("HyuncelloKG: 설정 로드 실패: %s", e)

        # triple_query_sync eager import
        try:
            if not self._kg.ensure_triple_query():
                logger.warning("hyuncello_kg triple_query_sync eager import 실패")
        except Exception as e:
            logger.warning("HyuncelloKG: ensure_triple_query 예외: %s", e)

        logger.info(f"HyuncelloKG 초기화: session={session_id}, platform={self._platform}")

    def get_tool_schemas(self) -> list[dict]:
        return get_tool_schemas()

    def handle_tool_call(self, tool_name: str, args: dict, **kwargs) -> str:
        if self._breaker.is_open():
            return json.dumps({"error": "KG circuit breaker open — cooling down"})
        try:
            if tool_name == "kg_search":
                query = args.get("query", "")
                top_k = args.get("top_k", 10)
                results = self._kg.search(query, top_k=top_k)
                if not results:
                    entities = [q.strip() for q in query.split() if len(q.strip()) >= 2]
                    if entities:
                        results = self._kg.search_graph_direct(entities, top_k=top_k)
                self._breaker.record_success()
                return json.dumps({"results": results}, ensure_ascii=False)

            elif tool_name == "kg_insert":
                entity_name = args.get("entity_name", "")
                entity_type = args.get("entity_type", "unknown")
                description = args.get("description", "")
                rel_source = args.get("relation_source")
                rel_target = args.get("relation_target")
                rel_type = args.get("relation_type", "")
                rel_desc = args.get("relation_description", "")
                ok = self._kg.insert_entity(entity_name, entity_type, description, origin="hermes")
                if rel_source and rel_target:
                    ok = self._kg.insert_relation(rel_source, rel_target, rel_type, rel_desc, origin="hermes") and ok
                self._breaker.record_success()
                return json.dumps({"success": ok, "entity": entity_name}, ensure_ascii=False)

            elif tool_name == "kg_factcheck":
                entity_name = args.get("entity_name", "")
                result = self._kg.factcheck(entity_name)
                if result is None:
                    return json.dumps({"error": f"엔티티 '{entity_name}' 없음"}, ensure_ascii=False)
                self._breaker.record_success()
                return json.dumps(result, ensure_ascii=False)

            else:
                return json.dumps({"error": f"알 수 없는 툴: {tool_name}"})

        except Exception as e:
            self._breaker.record_failure()
            logger.error(f"툴 호출 오류 ({tool_name}): {e}")
            return json.dumps({"error": str(e)}, ensure_ascii=False)

    def get_config_schema(self) -> list[dict]:
        return get_config_schema()

    def save_config(self, values: dict, hermes_home: str) -> None:
        config_path = Path(hermes_home) / "hyuncello_kg.json"
        try:
            config_path.parent.mkdir(parents=True, exist_ok=True)
            existing = {}
            if config_path.exists():
                existing = json.loads(config_path.read_text(encoding="utf-8"))
            existing.update(values)
            config_path.write_text(json.dumps(existing, indent=2, ensure_ascii=False), encoding="utf-8")
        except Exception as e:
            logger.error(f"설정 저장 실패: {e}")

    def system_prompt_block(self) -> str:
        G = self._kg.get_graph()
        if G is None:
            return ""
        stats = f"KG: {G.number_of_nodes()}개 엔티티 / {G.number_of_edges()}개 관계 로드됨"
        return f"\n[Hyuncello KG] {stats}. kg_search로 검색, kg_insert로 삽입, kg_factcheck으로 출처 확인 가능.\n"

    # ── Lifecycle hooks ──

    def on_turn_start(self, turn_number: int, message: str, **kwargs) -> None:
        if self._shutdown_flag or self._breaker.is_open():
            return
        if not self._config.get("auto_prefetch", True):
            return
        if self._prefetch._first_turn and message:
            self._prefetch._first_turn = False
            logger.info(f"KG on_turn_start: 첫 턴 prefetch 시작 (turn={turn_number})")
            self._prefetch.start(message)

    def prefetch(self, query: str, *, session_id: str = "", **kwargs) -> str:
        return self._prefetch.get()

    def queue_prefetch(self, query: str, *, session_id: str = "", **kwargs) -> None:
        if self._shutdown_flag or self._breaker.is_open():
            return
        if not self._config.get("auto_prefetch", True):
            return
        self._prefetch.start(query)

    def sync_turn(self, user_content: str, assistant_content: str, *, session_id: str = "", messages=None, **kwargs) -> None:
        if self._shutdown_flag:
            return
        if not self._config.get("auto_sync", True):
            return
        if self._agent_context != "primary":
            return
        if self._breaker.is_open():
            return
        if not user_content or len(user_content.strip()) < 5:
            return

        if self._sync_thread and self._sync_thread.is_alive():
            self._sync_thread.join(timeout=5.0)

        def _do_sync():
            try:
                entities = extract_entities_mecab(user_content, assistant_content)
                if not entities:
                    entities = extract_entities_llm(user_content, assistant_content)
                    if entities:
                        logger.info(f"sync_turn: MeCab 빈 결과, LLM 폴백 {len(entities)}개 추출")
                inserted = insert_entities(entities, self._kg, source="hermes_sync", session_id=self._session_id)
                logger.info(f"sync_turn: {len(entities)}개 추출, {inserted}개 삽입")
                self._breaker.record_success()
            except Exception as e:
                logger.error(f"sync_turn 오류: {e}")
                self._breaker.record_failure()

        self._sync_thread = threading.Thread(target=_do_sync, daemon=True, name="kg-sync")
        self._sync_thread.start()

    def on_memory_write(self, action: str, target: str, content: str, metadata=None, **kwargs) -> None:
        if self._breaker.is_open():
            return
        try:
            if action in ("add", "replace") and target in ("user", "memory"):
                entities = extract_entities_llm(content, "")
                if entities:
                    insert_entities(entities, self._kg, source="hermes_memory", session_id=self._session_id)
                else:
                    if len(content.strip()) >= 20:
                        self._kg.insert_entity(
                            f"memory:{content[:80]}",
                            "memory_note",
                            content,
                            origin="hermes_memory"
                        )
        except Exception as e:
            logger.error(f"on_memory_write 미러링 오류: {e}")

    def on_session_end(self, messages: list, **kwargs) -> None:
        if self._sync_thread and self._sync_thread.is_alive():
            self._sync_thread.join(timeout=10.0)
        self._prefetch.shutdown()
        try:
            self._kg.save()
        except Exception as e:
            logger.error(f"세션 종료 저장 오류: {e}")
        self._invalidate_module_cache()

    def shutdown(self) -> None:
        self._shutdown_flag = True
        self._prefetch.shutdown()
        if self._sync_thread and self._sync_thread.is_alive():
            self._sync_thread.join(timeout=10.0)
        try:
            self._kg.save()
        except Exception:
            pass

    def _invalidate_module_cache(self) -> None:
        prefixes = [
            "plugins.memory.hyuncello_kg",
            "_hermes_user_memory.hyuncello_kg",
            "hyuncello_kg",
        ]
        removed = []
        for key in list(sys.modules):
            for prefix in prefixes:
                if key == prefix or key.startswith(prefix + "."):
                    del sys.modules[key]
                    removed.append(key)
        if removed:
            logger.info(f"핫리로드: {len(removed)}개 모듈 캐시 무효화 — {removed}")

    def _workspace_path(self) -> Path:
        return Path(os.path.expanduser("~/.hermes/plugins/hyuncello_kg/workspace"))

    def _load_config(self) -> None:
        config_path = Path(self._hermes_home) / "hyuncello_kg.json"
        self._config = {}
        try:
            if config_path.exists():
                self._config = json.loads(config_path.read_text(encoding="utf-8"))
        except Exception as e:
            logger.warning(f"설정 로드 실패: {e}")
        ws = self._config.get("workspace_path", "")
        if ws:
            self._kg = _KGClient(workspace_path=ws)


# ── 플러그인 등록 ──

def register(ctx) -> None:
    """Hermes memory plugin discovery에서 호출"""
    ctx.register_memory_provider(HyuncelloKGMemoryProvider())
