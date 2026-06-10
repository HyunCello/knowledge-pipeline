"""
Slack → MD 수집기
BaseCollector 상속 — 증분 + 스레드 병합 + lag margin
"""
import re
import time
import logging
from datetime import datetime, timezone
from pathlib import Path
from .base import BaseCollector, SourceRecord
from ..common.slack_api import SlackAPI

logger = logging.getLogger("hyuncello_kg.ingest.slack")


class SlackCollector(BaseCollector):
    """Slack 채널 메시지 → Obsidian sources/slack/ MD"""

    source_name = "slack"
    cursor_field = "ts"  # Slack 타임스탬프

    def __init__(self, source_cfg: dict, ingest_cfg: dict):
        super().__init__(source_cfg, ingest_cfg)
        token_key = source_cfg.get("token_key", "SLACK_USER_TOKEN")
        self.api = SlackAPI(token_key=token_key)
        self._user_map: dict[str, str] | None = None

    def _get_user_map(self) -> dict[str, str]:
        if self._user_map is None:
            self._user_map = self.api.get_user_map()
        return self._user_map

    def _get_targets(self) -> list[dict]:
        return self.cfg.get("channels", [])

    def _fetch_target(self, target: dict, since: str | None, until: str | None) -> list[SourceRecord]:
        """단일 채널 수집 → SourceRecord 리스트"""
        ch_name = target.get("name", "")
        if not ch_name:
            return []

        # 채널 ID 해석
        ch_id = target.get("id") or self.api.get_channel_id(ch_name)
        if not ch_id:
            raise RuntimeError(f"채널 '{ch_name}' 찾을 수 없음")

        # 증분: state에서 마지막 커서
        oldest = since
        if oldest is None:
            state_entry = self.state.get(ch_name, {})
            oldest = state_entry.get("last_cursor")

        # Slack API는 Unix 타임스탬프 사용
        oldest_ts = self._to_slack_ts(oldest)
        latest_ts = self._to_slack_ts(until)

        # 메시지 조회
        messages = self.api.get_messages(ch_id, oldest=oldest_ts, latest=latest_ts)
        max_msgs = self.cfg.get("max_messages_per_channel")
        if max_msgs:
            messages = messages[:max_msgs]

        if not messages:
            return []

        # 스레드 그룹화
        thread_merge = self.cfg.get("thread_merge", True)
        records = []

        if thread_merge:
            thread_map: dict[str, list[dict]] = {}  # thread_ts → [msgs]
            standalone: list[dict] = []

            for msg in messages:
                thread_ts = msg.get("thread_ts")
                if thread_ts and thread_ts != msg.get("ts"):
                    # 답글
                    if thread_ts not in thread_map:
                        thread_map[thread_ts] = []
                    thread_map[thread_ts].append(msg)
                elif thread_ts:
                    # 부모
                    if thread_ts not in thread_map:
                        thread_map[thread_ts] = []
                    thread_map[thread_ts].insert(0, msg)
                else:
                    standalone.append(msg)

            # 스레드 → SourceRecord
            for thread_ts, thread_msgs in thread_map.items():
                content = self._format_thread(thread_msgs, ch_name)
                records.append(SourceRecord(
                    id=f"{ch_id}:{thread_ts}",
                    source="slack",
                    type="thread",
                    content=content,
                    cursor_value=thread_ts,
                    metadata={"channel": ch_name, "thread_ts": thread_ts, "msg_count": len(thread_msgs)},
                ))

            # 독립 메시지 → SourceRecord
            for msg in standalone:
                ts = msg.get("ts", "0")
                content = self._format_thread([msg], ch_name)
                records.append(SourceRecord(
                    id=f"{ch_id}:{ts}",
                    source="slack",
                    type="message",
                    content=content,
                    cursor_value=ts,
                    metadata={"channel": ch_name, "ts": ts},
                ))
        else:
            # 스레드 병합 없이 각 메시지 개별
            for msg in messages:
                ts = msg.get("ts", "0")
                content = self._format_thread([msg], ch_name)
                records.append(SourceRecord(
                    id=f"{ch_id}:{ts}",
                    source="slack",
                    type="message",
                    content=content,
                    cursor_value=ts,
                    metadata={"channel": ch_name, "ts": ts},
                ))

        return records

    def _record_to_md(self, record: SourceRecord) -> tuple[str, str]:
        """SourceRecord → (상대경로, 마크다운)"""
        ch_name = record.metadata.get("channel", "unknown")
        if record.type == "thread":
            ts_num = record.metadata.get("thread_ts", "0").replace(".", "")
            filename = f"thread_{ts_num}.md"
        else:
            ts_num = record.metadata.get("ts", "0").replace(".", "")
            filename = f"msg_{ts_num}.md"
        return f"{ch_name}/{filename}", record.content

    def _format_thread(self, messages: list[dict], channel_name: str) -> str:
        """스레드 메시지를 하나의 MD로 포맷"""
        if not messages:
            return ""
        user_map = self._get_user_map()
        lines = []
        parent = messages[0]
        ts = float(parent.get("ts", "0"))
        date_str = datetime.fromtimestamp(ts).strftime("%Y-%m-%d %H:%M")
        author = user_map.get(parent.get("user", ""), "unknown")

        lines.append(f"# [{channel_name}] {author} — {date_str}")
        lines.append(f"\n> channel: `{channel_name}` | author: `{author}` | ts: `{parent['ts']}`\n")

        # 부모 메시지
        text = parent.get("text", "")
        lines.append(f"## {author}\n\n{text}\n")

        # 답글
        if len(messages) > 1:
            lines.append("\n---\n\n## 답글\n")
            for msg in messages[1:]:
                reply_author = user_map.get(msg.get("user", ""), "unknown")
                reply_ts = float(msg.get("ts", "0"))
                reply_date = datetime.fromtimestamp(reply_ts).strftime("%H:%M")
                reply_text = msg.get("text", "")
                lines.append(f"\n### {reply_author} ({reply_date})\n\n{reply_text}\n")

        return "\n".join(lines)

    def validate_connection(self) -> bool:
        """Slack 연결 테스트"""
        try:
            channels = self.api.list_channels()
            return len(channels) > 0
        except Exception as e:
            logger.error(f"Slack 연결 실패: {e}")
            return False

    @staticmethod
    def _to_slack_ts(value: str | None) -> str | None:
        """ISO 타임스탬프 → Slack Unix 타임스탬프"""
        if value is None:
            return None
        try:
            dt = datetime.fromisoformat(value.replace("Z", "+00:00"))
            return str(dt.timestamp())
        except (ValueError, AttributeError):
            # 이미 Unix 타임스탬프인 경우
            return value
