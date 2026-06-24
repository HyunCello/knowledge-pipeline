"""Hyuncello KG MemoryProvider — Go Bridge 래핑

Go 바이너리 hyuncello-kg를 subprocess로 호출.
Python 직접 의존성 전부 제거.
"""
import json
import logging
import os
import subprocess
import threading
from pathlib import Path
from typing import Any, Optional, Union

logger = logging.getLogger("hermes.memory.hyuncello_kg")

# Go 바이너리 경로
_PLUGIN_DIR = Path(__file__).resolve().parent.parent.parent  # ~/.hermes/plugins/hyuncello_kg
_GO_BIN = _PLUGIN_DIR / "bin" / "hyuncello-kg"
_DUCKDB_PATH = _PLUGIN_DIR / "workspace" / "duckdb_kg.duckdb"


class HyuncelloKGMemoryProvider:
    """Hermes MemoryProvider — Go hyuncello-kg 바이너리 래핑"""

    @property
    def name(self) -> str:
        return "hyuncello_kg"

    @classmethod
    def is_available(cls) -> bool:
        return _DUCKDB_PATH.exists()

    def initialize(self, session_id: str, **kwargs) -> None:
        self._session_id = session_id
        self._platform = kwargs.get("platform", "cli")
        self._agent_context = kwargs.get("agent_context", "primary")
        self._hermes_home = kwargs.get("hermes_home", os.path.expanduser("~/.hermes"))
        self._shutdown_flag = False
        self._sync_thread: Optional[threading.Thread] = None
        self._prefetch_cache = None
        self._prefetch_thread: Optional[threading.Thread] = None

        # 설정 로드
        self._config = {}
        config_path = Path(self._hermes_home) / "hyuncello_kg.json"
        if config_path.exists():
            try:
                self._config = json.loads(config_path.read_text(encoding="utf-8"))
            except Exception:
                pass

        # Go 바이너리 확인
        if not _GO_BIN.exists():
            logger.warning(f"Go 바이너리 없음: {_GO_BIN}")
        else:
            logger.info(f"HyuncelloKG 초기화: session={session_id}, bin={_GO_BIN}")

    def _go_call(self, *args: str, input_data: str = "") -> Union[dict, list, None]:
        """Go 바이너리 subprocess 호출 → JSON 파싱"""
        cmd = [str(_GO_BIN)] + list(args) + ["--db", str(_DUCKDB_PATH)]
        try:
            result = subprocess.run(
                cmd,
                capture_output=True,
                text=True,
                timeout=30,
                input=input_data if input_data else None,
            )
            if result.returncode != 0:
                logger.error(f"Go 호출 오류: {result.stderr[:500]}")
                return None
            return json.loads(result.stdout)
        except subprocess.TimeoutExpired:
            logger.error("Go 호출 타임아웃 (30s)")
            return None
        except json.JSONDecodeError as e:
            logger.error(f"Go 응답 JSON 파싱 실패: {e}")
            return None
        except Exception as e:
            logger.error(f"Go 호출 예외: {e}")
            return None

    def get_tool_schemas(self) -> list[dict]:
        return [
            {
                "name": "kg_search",
                "description": "KG²RAG 검색: graph + vector + keyword 3-way 병렬 → RRF 병합",
                "parameters": {
                    "type": "object",
                    "properties": {
                        "query": {"type": "string", "description": "검색 쿼리"},
                        "top_k": {"type": "integer", "description": "최대 결과 수", "default": 10},
                    },
                    "required": ["query"],
                },
            },
            {
                "name": "kg_insert",
                "description": "KG에 엔티티/관계 삽입",
                "parameters": {
                    "type": "object",
                    "properties": {
                        "entity_name": {"type": "string", "description": "엔티티 이름"},
                        "entity_type": {"type": "string", "description": "엔티티 타입", "default": "unknown"},
                        "description": {"type": "string", "description": "설명"},
                        "relation_source": {"type": "string", "description": "관계 소스 엔티티"},
                        "relation_target": {"type": "string", "description": "관계 타겟 엔티티"},
                        "relation_type": {"type": "string", "description": "관계 타입"},
                    },
                    "required": ["entity_name"],
                },
            },
            {
                "name": "kg_factcheck",
                "description": "엔티티 팩트체크: 출처, 관계, 신뢰도 확인",
                "parameters": {
                    "type": "object",
                    "properties": {
                        "entity_name": {"type": "string", "description": "확인할 엔티티"},
                    },
                    "required": ["entity_name"],
                },
            },
        ]

    def handle_tool_call(self, tool_name: str, args: dict, **kwargs) -> str:
        try:
            if tool_name == "kg_search":
                query = args.get("query", "")
                top_k = args.get("top_k", 10)
                result = self._go_call("query", query, "--json", "--top-k", str(top_k))
                if result is None:
                    return json.dumps({"error": "KG 검색 실패"}, ensure_ascii=False)
                return json.dumps(result, ensure_ascii=False)

            elif tool_name == "kg_insert":
                entity_name = args.get("entity_name", "")
                entity_type = args.get("entity_type", "unknown")
                description = args.get("description", "")
                rel_source = args.get("relation_source", "")
                rel_target = args.get("relation_target", "")
                rel_type = args.get("relation_type", "")

                cmd_args = ["insert", entity_name, "--json",
                           "--type", entity_type,
                           "--source", "hermes"]
                if description:
                    cmd_args += ["--desc", description]
                if rel_source and rel_target and rel_type:
                    cmd_args += ["--rel-source", rel_source,
                                "--rel-target", rel_target,
                                "--rel-type", rel_type]

                result = self._go_call(*cmd_args)
                if result is None:
                    return json.dumps({"error": "KG 삽입 실패"}, ensure_ascii=False)
                return json.dumps(result, ensure_ascii=False)

            elif tool_name == "kg_factcheck":
                entity_name = args.get("entity_name", "")
                # get-node로 노드 정보 + hop으로 관계
                node = self._go_call("get-node", entity_name, "--json")
                hop = self._go_call("hop", entity_name, "--json", "--top-k", "10")
                if node is None:
                    return json.dumps({"error": f"엔티티 '{entity_name}' 없음"}, ensure_ascii=False)
                result = {"entity": entity_name, "node": node, "relations": hop}
                return json.dumps(result, ensure_ascii=False)

            else:
                return json.dumps({"error": f"알 수 없는 툴: {tool_name}"})

        except Exception as e:
            logger.error(f"툴 호출 오류 ({tool_name}): {e}")
            return json.dumps({"error": str(e)}, ensure_ascii=False)

    def get_config_schema(self) -> list[dict]:
        return []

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
        # Go stats 호출
        result = self._go_call("stats", "--json")
        if result is None:
            return ""
        nodes = result.get("nodes", 0) if isinstance(result, dict) else 0
        edges = result.get("edges", 0) if isinstance(result, dict) else 0
        return f"\n[Hyuncello KG] KG: {nodes}개 엔티티 / {edges}개 관계 로드됨. kg_search로 검색, kg_insert로 삽입, kg_factcheck으로 출처 확인 가능.\n"

    # ── Lifecycle hooks ──

    def on_turn_start(self, turn_number: int, message: str, **kwargs) -> None:
        """매 턴 시작 시 prefetch 캐시 대기"""
        if hasattr(self, '_prefetch_thread') and self._prefetch_thread and self._prefetch_thread.is_alive():
            self._prefetch_thread.join(timeout=3.0)

    def prefetch(self, query: str, *, session_id: str = "", **kwargs) -> str:
        """대화 시작 시 KG에서 관련 컨텍스트 prefetch"""
        logger.info(f"prefetch: query='{query[:80]}' session={session_id}")
        result = self._go_call("query", query, "--json", "--top-k", "5")
        if result is None or not isinstance(result, dict):
            logger.warning(f"prefetch: no result for query='{query[:80]}'")
            return ""

        results = result.get("search_results", [])
        if not results:
            logger.info(f"prefetch: empty results for query='{query[:80]}'")
            return ""

        lines = ["[KG Prefetch] 관련 지식:"]
        for r in results[:5]:
            src = r.get("source", "?")
            content = r.get("content", "")[:200]
            score = r.get("score", 0)
            lines.append(f"  [{src}] {content} (score={score:.4f})")

        logger.info(f"prefetch: returning {len(results)} results for query='{query[:80]}'")
        return "\n".join(lines) + "\n"

    def queue_prefetch(self, query: str, *, session_id: str = "", **kwargs) -> None:
        """비동기 prefetch — 결과는 다음 system_prompt_block에서 반영"""
        def _do_prefetch():
            result = self._go_call("query", query, "--json", "--top-k", "5")
            if result and isinstance(result, dict):
                self._prefetch_cache = result
        self._prefetch_cache = None
        self._prefetch_thread = threading.Thread(target=_do_prefetch, daemon=True, name="kg-prefetch")
        self._prefetch_thread.start()

    def sync_turn(
        self,
        user_content: str,
        assistant_content: str,
        *,
        session_id: str = "",
        messages=None,
        **kwargs,
    ) -> None:
        """Persist a completed turn to the KG (Hermes calls this after each turn).

        Delegates to the alembic pipeline: extract entities/relations from
        the user message and upsert into the KG.
        """
        if self._shutdown_flag:
            return
        if not self._config.get("auto_sync", True):
            return
        if self._agent_context != "primary":
            return
        if not user_content or len(user_content.strip()) < 5:
            return

        def _do_sync():
            try:
                result = self._go_call("alembic", user_content, "--json")
                if result:
                    logger.info(f"sync_turn: extracted={result.get('extracted',0)}, inserted={result.get('inserted',0)}, updated={result.get('updated',0)}")
            except Exception as e:
                logger.error(f"sync_turn error: {e}")

        self._sync_thread = threading.Thread(target=_do_sync, daemon=True, name="kg-sync")
        self._sync_thread.start()

    def on_memory_write(self, action: str, target: str, content: str, metadata=None, **kwargs) -> None:
        pass  # Go extract로 이관 예정

    def on_session_end(self, messages: list, **kwargs) -> None:
        if self._sync_thread and self._sync_thread.is_alive():
            self._sync_thread.join(timeout=10.0)

    def shutdown(self) -> None:
        self._shutdown_flag = True
        if self._sync_thread and self._sync_thread.is_alive():
            self._sync_thread.join(timeout=10.0)


def register(ctx) -> None:
    """Hermes memory plugin discovery에서 호출"""
    ctx.register_memory_provider(HyuncelloKGMemoryProvider())
