"""
Notion → MD 수집기
BaseCollector 상속 — DB 쿼리 + 페이지 재귀 + 마크다운 변환
"""
import re
import logging
from datetime import datetime, timezone
from pathlib import Path
from .base import BaseCollector, SourceRecord
from ..common.notion_api import NotionAPI

logger = logging.getLogger("hyuncello_kg.ingest.notion")


class NotionCollector(BaseCollector):
    """Notion 페이지/DB → Obsidian sources/notion/ MD"""

    source_name = "notion"
    cursor_field = "last_edited_time"

    def __init__(self, source_cfg: dict, ingest_cfg: dict):
        super().__init__(source_cfg, ingest_cfg)
        token_key = source_cfg.get("token_key", "NOTION_API_KEY")
        api_version = source_cfg.get("api_version", "2025-09-03")
        self.api = NotionAPI(token_key=token_key, api_version=api_version)

    def _get_targets(self) -> list[dict]:
        """수집 타겟 = databases + pages"""
        targets = []
        for db in self.cfg.get("databases", []):
            db["_type"] = "database"
            targets.append(db)
        for page in self.cfg.get("pages", []):
            page["_type"] = "page"
            targets.append(page)
        return targets

    def _fetch_target(self, target: dict, since: str | None, until: str | None) -> list[SourceRecord]:
        """단일 타겟(DB 또는 페이지) 수집"""
        target_type = target.get("_type", "")
        target_name = target.get("name", "")
        target_id = target.get("id", "")

        if not target_id:
            raise RuntimeError(f"Notion 타겟 '{target_name}'에 ID 없음")

        records = []

        if target_type == "database":
            records = self._fetch_database(target_id, target_name, since, until)
        elif target_type == "page":
            records = self._fetch_page(target_id, target_name, since, until)

        return records

    def _fetch_database(self, db_id: str, db_name: str, since: str | None, until: str | None) -> list[SourceRecord]:
        """DB 행 수집"""
        # 증분 필터
        body = {}
        if since:
            body["filter"] = {
                "property": "last_edited_time",
                "date": {"after": since}
            }

        records = []
        for row in self.api.iter_database_rows(db_id, body=body if body else None):
            row_id = row.get("id", "")
            # DB 행 → 페이지 마크다운
            page_md = self._row_to_md(row, db_name)
            if not page_md:
                continue

            last_edited = row.get("last_edited_time", "")
            title = self._extract_title(row) or row_id[:8]
            records.append(SourceRecord(
                id=f"notion:{db_name}:{row_id}",
                source="notion",
                type="db_row",
                content=page_md,
                cursor_value=last_edited,
                metadata={"db_name": db_name, "page_id": row_id, "title": title},
            ))

        return records

    def _fetch_page(self, page_id: str, page_name: str, since: str | None, until: str | None) -> list[SourceRecord]:
        """페이지 수집 (하위 포함)"""
        max_depth = self.cfg.get("max_depth", 3)
        include_children = self.cfg.get("include_children", True)

        records = []
        try:
            if include_children:
                page = self.api.get_page_with_children(page_id, max_depth=max_depth)
            else:
                page = self.api.get_page(page_id)
                page["_markdown"] = self.api.get_page_markdown(page_id)
                page["_children"] = []

            content = self._page_to_md(page, page_name)
            last_edited = page.get("last_edited_time", "")

            records.append(SourceRecord(
                id=f"notion:page:{page_id}",
                source="notion",
                type="page",
                content=content,
                cursor_value=last_edited,
                metadata={"page_name": page_name, "page_id": page_id},
            ))

            # 하위 페이지도 별도 레코드로
            for child in page.get("_children", []):
                child_name = child.get("title", "") or child.get("id", "")[:8]
                child_md = self._page_to_md(child, child_name)
                child_last_edited = child.get("last_edited_time", "")
                records.append(SourceRecord(
                    id=f"notion:page:{child['id']}",
                    source="notion",
                    type="page",
                    content=child_md,
                    cursor_value=child_last_edited,
                    metadata={"page_name": child_name, "page_id": child["id"], "parent": page_name},
                ))

        except Exception as e:
            raise RuntimeError(f"페이지 '{page_name}' 수집 실패: {e}")

        return records

    def _record_to_md(self, record: SourceRecord) -> tuple[str, str]:
        """SourceRecord → (상대경로, 마크다운)"""
        if record.type == "db_row":
            db_name = record.metadata.get("db_name", "unknown")
            title = re.sub(r'[^\w\-.가-힣]', '_', record.metadata.get("title", record.id[:8]))
            return f"{db_name}/{title}.md", record.content
        else:
            page_name = record.metadata.get("page_name", "unknown")
            safe_name = re.sub(r'[^\w\-.가-힣]', '_', page_name)
            return f"pages/{safe_name}.md", record.content

    def _row_to_md(self, row: dict, db_name: str) -> str:
        """DB 행 → 마크다운"""
        title = self._extract_title(row) or "untitled"
        lines = [f"# {title}"]
        lines.append(f"\n> db: `{db_name}` | id: `{row.get('id', '')}`")
        last_edited = row.get("last_edited_time", "")
        if last_edited:
            lines.append(f"> last_edited: `{last_edited}`")
        lines.append("")

        # 속성 출력
        props = row.get("properties", {})
        if props:
            lines.append("## 속성\n")
            for prop_name, prop_val in props.items():
                val_str = self._property_to_str(prop_val)
                if val_str:
                    lines.append(f"- **{prop_name}**: {val_str}")
            lines.append("")

        return "\n".join(lines)

    def _page_to_md(self, page: dict, page_name: str) -> str:
        """페이지 → 마크다운"""
        title = self._extract_title(page) or page_name
        lines = [f"# {title}"]
        lines.append(f"\n> page_id: `{page.get('id', '')}` | type: `{page.get('type', 'page')}`")
        last_edited = page.get("last_edited_time", "")
        if last_edited:
            lines.append(f"> last_edited: `{last_edited}`")
        lines.append("")

        # 마크다운 본문
        md = page.get("_markdown", "")
        if md:
            lines.append(md)

        return "\n".join(lines)

    @staticmethod
    def _extract_title(page_or_row: dict) -> str:
        """페이지/행에서 제목 추출"""
        # 페이지의 title 속성
        props = page_or_row.get("properties", {})
        for prop_name, prop_val in props.items():
            if isinstance(prop_val, dict) and prop_val.get("type") == "title":
                title_items = prop_val.get("title", [])
                return "".join(t.get("plain_text", "") for t in title_items)
        # 페이지 자체 title 필드
        title_items = page_or_row.get("title", [])
        if isinstance(title_items, list):
            return "".join(t.get("plain_text", "") for t in title_items if isinstance(t, dict))
        if isinstance(title_items, str):
            return title_items
        return ""

    @staticmethod
    def _property_to_str(prop: dict) -> str:
        """Notion 속성값 → 문자열"""
        prop_type = prop.get("type", "")
        if prop_type == "title":
            items = prop.get("title", [])
            return "".join(t.get("plain_text", "") for t in items)
        elif prop_type == "rich_text":
            items = prop.get("rich_text", [])
            return "".join(t.get("plain_text", "") for t in items)
        elif prop_type == "select":
            sel = prop.get("select", {})
            return sel.get("name", "") if isinstance(sel, dict) else str(sel)
        elif prop_type == "multi_select":
            return ", ".join(s.get("name", "") for s in prop.get("multi_select", []))
        elif prop_type == "date":
            date_val = prop.get("date", {})
            if isinstance(date_val, dict):
                start = date_val.get("start", "")
                end = date_val.get("end", "")
                return f"{start}~{end}" if end else start
            return str(date_val) if date_val else ""
        elif prop_type == "people":
            return ", ".join(p.get("name", "") for p in prop.get("people", []))
        elif prop_type == "checkbox":
            return "✅" if prop.get("checkbox") else "☐"
        elif prop_type == "number":
            return str(prop.get("number", ""))
        elif prop_type == "url":
            return prop.get("url", "")
        elif prop_type == "email":
            return prop.get("email", "")
        else:
            return ""

    def validate_connection(self) -> bool:
        """Notion 연결 테스트"""
        try:
            results, _ = self.api.search(query="", page_size=1)
            return True
        except Exception as e:
            logger.error(f"Notion 연결 실패: {e}")
            return False
