"""
Linear GraphQL API 래퍼
bare key 인증, 커서 기반 페이지네이션
"""
import json
import logging
from typing import Any, Iterator
from .base_api import BaseAPIClient

logger = logging.getLogger("hyuncello_kg")

# 기본 쿼리 프래그먼트
ISSUE_FIELDS = """
id identifier title description
state { name type }
assignee { id name }
priority labels { nodes { name id } }
project { id name }
parent { identifier }
createdAt updatedAt completedAt dueDate
estimate
"""

COMMENT_FIELDS = """
id body user { name } createdAt
"""


class LinearAPI(BaseAPIClient):
    """Linear GraphQL API 클라이언트"""

    BASE_URL = "https://api.linear.app"
    RATE_LIMIT_BUFFER = 0.3  # 1500 req/hour → ~0.4 req/s 허용

    def __init__(self, token_key: str = "LINEAR_API_KEY"):
        super().__init__(token_key=token_key, auth_type="bare")

    def request(self, method: str = "POST", path: str = "/graphql", max_retries: int = 3, **kwargs) -> dict:
        """GraphQL POST 요청 — dict 반환"""
        resp = super().request(method, path, max_retries=max_retries, **kwargs)
        data = resp.json()
        if "errors" in data:
            for err in data["errors"]:
                logger.error(f"GraphQL error: {err.get('message', 'unknown')}")
            raise RuntimeError(f"GraphQL errors: {[e.get('message') for e in data['errors']]}")
        return data.get("data", {})

    def execute_query(self, query: str, variables: dict | None = None) -> dict:
        """GraphQL 쿼리 실행"""
        body = {"query": query}
        if variables:
            body["variables"] = variables
        return self.request(json=body)

    # ── 팀 ──

    def list_teams(self) -> list[dict]:
        """전체 팀 목록"""
        data = self.execute_query("{ teams { nodes { id name key } } }")
        return data.get("teams", {}).get("nodes", [])

    def get_team_id(self, team_key: str) -> str | None:
        """팀 key로 ID 찾기"""
        teams = self.list_teams()
        for t in teams:
            if t["key"] == team_key:
                return t["id"]
        return None

    # ── 이슈 ──

    def list_issues(self, team_id: str, states: list[str] | None = None, after: str | None = None, first: int = 50) -> tuple[list[dict], str | None]:
        """
        팀 이슈 목록 (커서 기반 페이지네이션)
        Returns: (이슈 리스트, next_cursor or None)
        """
        state_filter = ""
        if states:
            # 상태 이름으로 필터
            state_filter = f', state: {{ name: {{ in: {json.dumps(states)} }} }}'

        filter_str = f'filter: {{ team: {{ id: {{ eq: "{team_id}" }} }}{state_filter} }}'
        after_str = f', after: "{after}"' if after else ""

        query = f"""{{
  issues({filter_str}, first: {first}{after_str}) {{
    nodes {{ {ISSUE_FIELDS} }}
    pageInfo {{ hasNextPage endCursor }}
  }}
}}"""

        data = self.execute_query(query)
        issues_data = data.get("issues", {})
        nodes = issues_data.get("nodes", [])
        page_info = issues_data.get("pageInfo", {})
        next_cursor = page_info.get("endCursor") if page_info.get("hasNextPage") else None
        return nodes, next_cursor

    def get_issue(self, issue_id: str) -> dict | None:
        """이슈 상세 (댓글 포함)"""
        query = f"""{{
  issue(id: "{issue_id}") {{
    {ISSUE_FIELDS}
    comments {{ nodes {{ {COMMENT_FIELDS} }} }}
    relations {{ nodes {{ type relatedIssue {{ id identifier title }} }} }}
  }}
}}"""
        data = self.execute_query(query)
        return data.get("issue")

    def get_issue_comments(self, issue_id: str) -> list[dict]:
        """이슈 댓글만 조회"""
        query = f"""{{
  issue(id: "{issue_id}") {{
    comments {{ nodes {{ {COMMENT_FIELDS} }} }}
  }}
}}"""
        data = self.execute_query(query)
        return data.get("issue", {}).get("comments", {}).get("nodes", [])

    # ── 프로젝트 ──

    def list_projects(self) -> list[dict]:
        """전체 프로젝트 목록"""
        data = self.execute_query("{ projects { nodes { id name state teams { nodes { id key } } } } }")
        return data.get("projects", {}).get("nodes", [])

    def get_project_issues(self, project_id: str, after: str | None = None, first: int = 50) -> tuple[list[dict], str | None]:
        """프로젝트 이슈 목록"""
        after_str = f', after: "{after}"' if after else ""
        query = f"""{{
  project(id: "{project_id}") {{
    issues(first: {first}{after_str}) {{
      nodes {{ {ISSUE_FIELDS} }}
      pageInfo {{ hasNextPage endCursor }}
    }}
  }}
}}"""
        data = self.execute_query(query)
        proj = data.get("project", {})
        if not proj:
            return [], None
        issues_data = proj.get("issues", {})
        page_info = issues_data.get("pageInfo", {})
        next_cursor = page_info.get("endCursor") if page_info.get("hasNextPage") else None
        return issues_data.get("nodes", []), next_cursor

    # ── 사이클 ──

    def get_current_cycle(self, team_id: str) -> dict | None:
        """팀의 현재 사이클"""
        query = f"""{{
  team(id: "{team_id}") {{
    cycles(first: 1, filter: {{ activeAt: {{ gt: "2000-01-01" }} }}) {{
      nodes {{ id name number startsAt endsAt }}
    }}
  }}
}}"""
        data = self.execute_query(query)
        nodes = data.get("team", {}).get("cycles", {}).get("nodes", [])
        return nodes[0] if nodes else None

    # ── 편의 ──

    def iter_all_issues(self, team_id: str, states: list[str] | None = None) -> Iterator[dict]:
        """팀의 모든 이슈 순회 (자동 페이지네이션)"""
        cursor = None
        while True:
            issues, next_cursor = self.list_issues(team_id, states=states, after=cursor)
            yield from issues
            if not next_cursor:
                break
            cursor = next_cursor
