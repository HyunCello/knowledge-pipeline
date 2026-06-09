"""
Linear → MD 수집기
BaseCollector 상속 — 증분 + 댓글/관계 포함 + 프로젝트/사이클 지원
"""
import re
import logging
from datetime import datetime, timezone
from pathlib import Path
from .base import BaseCollector, SourceRecord
from ..common.linear_api import LinearAPI

logger = logging.getLogger("hyuncello_kg.ingest.linear")


class LinearCollector(BaseCollector):
    """Linear 이슈 → Obsidian sources/linear/ MD"""

    source_name = "linear"
    cursor_field = "updatedAt"

    def __init__(self, source_cfg: dict, ingest_cfg: dict):
        super().__init__(source_cfg, ingest_cfg)
        token_key = source_cfg.get("token_key", "LINEAR_API_KEY")
        self.api = LinearAPI(token_key=token_key)
        self._team_ids: dict[str, str] = {}  # key → id 캐시

    def _get_targets(self) -> list[dict]:
        return self.cfg.get("teams", [])

    def _get_team_id(self, team_key: str) -> str | None:
        """팀 key → ID (캐시)"""
        if team_key in self._team_ids:
            return self._team_ids[team_key]
        # config에서 직접 지정된 ID
        for t in self.cfg.get("teams", []):
            if t.get("key") == team_key and t.get("id"):
                self._team_ids[team_key] = t["id"]
                return t["id"]
        # API로 조회
        tid = self.api.get_team_id(team_key)
        if tid:
            self._team_ids[team_key] = tid
        return tid

    def _fetch_target(self, target: dict, since: str | None, until: str | None) -> list[SourceRecord]:
        """단일 팀 이슈 수집"""
        team_key = target.get("key", "")
        if not team_key:
            return []

        team_id = self._get_team_id(team_key)
        if not team_id:
            raise RuntimeError(f"팀 '{team_key}' ID를 찾을 수 없음")

        # 증분: state에서 마지막 커서
        states_filter = self.cfg.get("states", None) or None
        include_comments = target.get("include_comments", self.cfg.get("include_comments", True))
        include_relations = target.get("include_relations", self.cfg.get("include_relations", True))

        # updatedAt 기반 증분
        updated_after = since
        if updated_after is None:
            state_entry = self.state.get(team_key, {})
            updated_after = state_entry.get("last_cursor")

        records = []
        for issue in self.api.iter_all_issues(team_id, states=states_filter):
            # 클라이언트 측 기간 필터
            if updated_after and issue.get("updatedAt", "") < updated_after:
                continue
            if until and issue.get("updatedAt", "") > until:
                continue

            # 댓글 조회
            comments = []
            if include_comments:
                try:
                    issue_detail = self.api.get_issue(issue["id"])
                    if issue_detail:
                        comments = issue_detail.get("comments", {}).get("nodes", [])
                except Exception as e:
                    logger.warning(f"이슈 {issue.get('identifier')} 댓글 조회 실패: {e}")

            content = self._format_issue(issue, comments, include_relations)
            records.append(SourceRecord(
                id=issue.get("identifier", issue["id"]),
                source="linear",
                type="issue",
                content=content,
                cursor_value=issue.get("updatedAt", ""),
                metadata={
                    "team": team_key,
                    "identifier": issue.get("identifier", ""),
                    "state": issue.get("state", {}).get("name", "") if isinstance(issue.get("state"), dict) else str(issue.get("state", "")),
                    "priority": issue.get("priority"),
                    "assignee": issue.get("assignee", {}).get("name", "") if isinstance(issue.get("assignee"), dict) else "",
                },
            ))

        return records

    def _record_to_md(self, record: SourceRecord) -> tuple[str, str]:
        """SourceRecord → (상대경로, 마크다운)"""
        team = record.metadata.get("team", "unknown")
        identifier = record.metadata.get("identifier", record.id)
        safe_id = re.sub(r'[^\w\-.]', '_', identifier)
        return f"{team}/{safe_id}.md", record.content

    def _format_issue(self, issue: dict, comments: list, include_relations: bool) -> str:
        """이슈 → 마크다운"""
        lines = []
        identifier = issue.get("identifier", "")
        title = issue.get("title", "")

        # 상태 정보
        state_obj = issue.get("state", {})
        state_name = state_obj.get("name", "") if isinstance(state_obj, dict) else str(state_obj)
        assignee_obj = issue.get("assignee", {})
        assignee = assignee_obj.get("name", "") if isinstance(assignee_obj, dict) else ""
        priority_map = {0: "None", 1: "Urgent", 2: "High", 3: "Medium", 4: "Low"}
        priority = priority_map.get(issue.get("priority", 0), "None")
        labels = [l["name"] for l in issue.get("labels", {}).get("nodes", [])] if isinstance(issue.get("labels"), dict) else []
        project_obj = issue.get("project", {})
        project = project_obj.get("name", "") if isinstance(project_obj, dict) else ""

        lines.append(f"# {identifier} | {title}")
        lines.append(f"\n> id: `{issue.get('id', '')}` | team: `{issue.get('team', '')}` | state: `{state_name}` | assignee: `{assignee}`")
        lines.append(f"> priority: {priority} | labels: {', '.join(labels) if labels else 'none'} | project: `{project}`")
        lines.append(f"> created: `{issue.get('createdAt', '')}` | updated: `{issue.get('updatedAt', '')}`")
        if issue.get("dueDate"):
            lines.append(f"> due: `{issue['dueDate']}`")
        lines.append("")

        # 설명
        description = issue.get("description", "") or ""
        if description:
            lines.append(f"## 설명\n\n{description}\n")

        # 댓글
        if comments:
            lines.append("## 댓글\n")
            for c in comments:
                c_user = c.get("user", {})
                c_name = c_user.get("name", "unknown") if isinstance(c_user, dict) else "unknown"
                c_date = c.get("createdAt", "")[:10]
                c_body = c.get("body", "")
                lines.append(f"### {c_name} ({c_date})\n\n{c_body}\n")

        return "\n".join(lines)

    def validate_connection(self) -> bool:
        """Linear 연결 테스트"""
        try:
            teams = self.api.list_teams()
            return len(teams) > 0
        except Exception as e:
            logger.error(f"Linear 연결 실패: {e}")
            return False
