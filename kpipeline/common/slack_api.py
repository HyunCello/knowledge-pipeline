"""
Slack Web API 래퍼
User Token(xoxp) 기반 — 봇이 아닌 사람 계정 권한
"""
import os
import json
import time
import httpx
from pathlib import Path
from typing import Any


class SlackAPI:
    """Slack Web API 클라이언트 (User Token)"""

    BASE_URL = "https://slack.com/api"

    def __init__(self, token: str | None = None):
        if token is None:
            # .env에서 읽기
            env_path = Path(os.path.expanduser("~/.hermes/.env"))
            if env_path.exists():
                with open(env_path) as f:
                    for line in f:
                        line = line.strip()
                        if line.startswith("SLACK_USER_TOKEN="):
                            token = line.split("=", 1)[1].strip().strip("'\"")
                            break
        self.token = token
        self.client = httpx.Client(
            base_url=self.BASE_URL,
            headers={"Authorization": f"Bearer {self.token}"},
            timeout=30,
        )

    def _paginate(self, method: str, params: dict, data_key: str, limit: int = 200) -> list[dict]:
        """커서 기반 페이지네이션"""
        results = []
        params = {**params, "limit": str(limit)}
        cursor = None

        while True:
            if cursor:
                params["cursor"] = cursor

            resp = self.client.get(method, params=params)
            resp.raise_for_status()
            body = resp.json()

            if not body.get("ok"):
                raise RuntimeError(f"Slack API error: {body.get('error', 'unknown')}")

            items = body.get(data_key, [])
            results.extend(items)

            # next cursor
            metadata = body.get("response_metadata", {})
            cursor = metadata.get("next_cursor")
            if not cursor:
                break

            # rate limit
            time.sleep(0.5)

        return results

    # ── 채널 ──

    def list_channels(self, types: str = "public_channel,private_channel") -> list[dict]:
        """전체 채널 목록"""
        return self._paginate("/conversations.list", {"types": types}, "channels")

    def get_channel_id(self, name: str) -> str | None:
        """채널 이름으로 ID 찾기"""
        channels = self.list_channels()
        for ch in channels:
            if ch["name"] == name:
                return ch["id"]
        return None

    def join_channel(self, channel_id: str) -> bool:
        """채널 참여"""
        resp = self.client.post("/conversations.join", json={"channel": channel_id})
        return resp.json().get("ok", False)

    # ── 메시지 ──

    def get_messages(self, channel_id: str, oldest: str | None = None, latest: str | None = None, limit: int = 200) -> list[dict]:
        """채널 메시지 조회 (커서 기반)"""
        params = {"channel": channel_id, "limit": str(limit)}
        if oldest:
            params["oldest"] = oldest
        if latest:
            params["latest"] = latest
        return self._paginate("/conversations.history", params, "messages")

    def get_thread_replies(self, channel_id: str, thread_ts: str) -> list[dict]:
        """스레드 답글 조회"""
        return self._paginate("/conversations.replies", {"channel": channel_id, "ts": thread_ts}, "messages")

    # ── 유저 ──

    def list_users(self) -> list[dict]:
        """워크스페이스 유저 목록"""
        return self._paginate("/users.list", {}, "members")

    def get_user_map(self) -> dict[str, str]:
        """유저 ID → 표시이름 매핑"""
        users = self.list_users()
        return {u["id"]: u.get("profile", {}).get("display_name") or u.get("name", u["id"]) for u in users if not u.get("is_bot")}

    # ── 파일 ──

    def get_file_url(self, file_id: str) -> str | None:
        """파일 다운로드 URL"""
        resp = self.client.get("/files.info", params={"file": file_id})
        body = resp.json()
        if body.get("ok"):
            return body["file"].get("url_private_download")
        return None

    def close(self):
        self.client.close()
