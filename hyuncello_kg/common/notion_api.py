"""
Notion REST API 래퍼
Bearer 인증, start_cursor 페이지네이션
"""
import logging
from typing import Any, Iterator
from .base_api import BaseAPIClient

logger = logging.getLogger("hyuncello_kg")


class NotionAPI(BaseAPIClient):
    """Notion REST API 클라이언트"""

    BASE_URL = "https://api.notion.com/v1"
    RATE_LIMIT_BUFFER = 0.4  # ~3 req/s

    def __init__(self, token_key: str = "NOTION_API_KEY", api_version: str = "2025-09-03"):
        super().__init__(token_key=token_key, auth_type="bearer")
        self.api_version = api_version

    def _get_headers(self) -> dict[str, str]:
        headers = super()._get_headers()
        headers["Notion-Version"] = self.api_version
        return headers

    # ── 검색 ──

    def search(self, query: str = "", filter_type: str | None = None, page_size: int = 100) -> tuple[list[dict], str | None]:
        """워크스페이스 검색"""
        body: dict[str, Any] = {"query": query, "page_size": page_size}
        if filter_type:
            body["filter"] = {"property": "object", "value": filter_type}

        resp = super().request("POST", "/search", json=body)
        data = resp.json()
        results = data.get("results", [])
        next_cursor = data.get("next_cursor")
        return results, next_cursor

    # ── 페이지 ──

    def get_page(self, page_id: str) -> dict:
        """페이지 메타데이터"""
        resp = super().request("GET", f"/pages/{page_id}")
        return resp.json()

    def get_page_markdown(self, page_id: str) -> str:
        """페이지 마크다운 내용"""
        resp = super().request("GET", f"/pages/{page_id}/markdown")
        data = resp.json()
        return data.get("markdown", "")

    def get_page_children(self, page_id: str, page_size: int = 100, start_cursor: str | None = None) -> tuple[list[dict], str | None]:
        """페이지 하위 블록"""
        params = {"page_size": page_size}
        if start_cursor:
            params["start_cursor"] = start_cursor
        resp = super().request("GET", f"/blocks/{page_id}/children", params=params)
        data = resp.json()
        return data.get("results", []), data.get("next_cursor")

    def iter_page_children(self, page_id: str) -> Iterator[dict]:
        """페이지 하위 블록 전체 순회"""
        cursor = None
        while True:
            blocks, next_cursor = self.get_page_children(page_id, start_cursor=cursor)
            yield from blocks
            if not next_cursor:
                break
            cursor = next_cursor

    # ── DB (data_sources) ──

    def query_database(self, database_id: str, body: dict | None = None, page_size: int = 100, start_cursor: str | None = None) -> tuple[list[dict], str | None]:
        """DB 쿼리 (data_sources API)"""
        req_body: dict[str, Any] = {"page_size": page_size}
        if body:
            req_body.update(body)
        if start_cursor:
            req_body["start_cursor"] = start_cursor

        resp = super().request("POST", f"/data_sources/{database_id}/query", json=req_body)
        data = resp.json()
        results = data.get("results", [])
        next_cursor = data.get("next_cursor")
        return results, next_cursor

    def iter_database_rows(self, database_id: str, body: dict | None = None) -> Iterator[dict]:
        """DB 전체 행 순회"""
        cursor = None
        while True:
            rows, next_cursor = self.query_database(database_id, body=body, start_cursor=cursor)
            yield from rows
            if not next_cursor:
                break
            cursor = next_cursor

    # ── 편의 ──

    def get_page_with_children(self, page_id: str, max_depth: int = 3, _depth: int = 0) -> dict:
        """페이지 + 하위 페이지 재귀 수집"""
        page = self.get_page(page_id)
        page["_markdown"] = self.get_page_markdown(page_id)
        page["_children"] = []

        if _depth < max_depth:
            for block in self.iter_page_children(page_id):
                if block.get("type") == "child_page":
                    child = self.get_page_with_children(block["id"], max_depth=max_depth, _depth=_depth + 1)
                    page["_children"].append(child)

        return page
