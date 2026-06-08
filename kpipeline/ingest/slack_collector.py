"""
Slack → MD 수집기
User Token(xoxp) 기반 증분 수집
스레드 병합 지원
"""
import os
import json
import time
from pathlib import Path
from datetime import datetime
from ..common.slack_api import SlackAPI
from ..common.config import get_config


class SlackCollector:
    """Slack 채널 메시지 → Obsidian sources/slack/ MD"""

    def __init__(self, token: str | None = None):
        self.api = SlackAPI(token)
        self.config = get_config()
        self.user_map = None

    def _load_state(self, state_path: Path) -> dict:
        """수집 상태 로드 (채널별 마지막 타임스탬프)"""
        if state_path.exists():
            try:
                return json.loads(state_path.read_text())
            except Exception:
                pass
        return {}

    def _save_state(self, state_path: Path, state: dict):
        """수집 상태 저장"""
        state_path.parent.mkdir(parents=True, exist_ok=True)
        state_path.write_text(json.dumps(state, indent=2, ensure_ascii=False))

    def _format_thread(self, messages: list[dict], channel_name: str) -> str:
        """
        스레드 메시지를 하나의 MD로 포맷
        부모 + 자식을 하나의 문서로 합침
        """
        if not messages:
            return ""

        user_map = self._get_user_map()
        lines = []
        parent = messages[0]

        # 헤더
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

    def _get_user_map(self) -> dict[str, str]:
        """유저 ID → 이름 매핑 (캐시)"""
        if self.user_map is None:
            self.user_map = self.api.get_user_map()
        return self.user_map

    def collect_channel(
        self,
        channel_name: str,
        output_dir: Path,
        oldest: str | None = None,
        thread_merge: bool = True,
        max_messages: int | None = None,
    ) -> dict:
        """
        단일 채널 수집

        Args:
            channel_name: 채널 이름 (e.g. "0_arobot_sw2")
            output_dir: 출력 디렉토리
            oldest: 이 타임스탬프 이후 메시지만
            thread_merge: 스레드 병합 여부
            max_messages: 최대 메시지 수

        Returns:
            {"messages": int, "threads": int, "files": int}
        """
        channel_id = self.api.get_channel_id(channel_name)
        if not channel_id:
            print(f"  ❌ 채널 '{channel_name}' 찾을 수 없음")
            return {"messages": 0, "threads": 0, "files": 0}

        # 채널 디렉토리
        ch_dir = output_dir / channel_name
        ch_dir.mkdir(parents=True, exist_ok=True)

        # 메시지 조회
        messages = self.api.get_messages(channel_id, oldest=oldest)
        if max_messages:
            messages = messages[:max_messages]

        if not messages:
            print(f"  {channel_name}: 새 메시지 없음")
            return {"messages": 0, "threads": 0, "files": 0}

        # 스레드 그룹화
        thread_map = {}  # thread_ts → [messages]
        standalone = []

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

        file_count = 0
        msg_count = len(messages)

        # 스레드 파일 작성
        for thread_ts, thread_msgs in thread_map.items():
            md = self._format_thread(thread_msgs, channel_name)
            if md:
                ts_num = thread_ts.replace(".", "")
                fpath = ch_dir / f"thread_{ts_num}.md"
                fpath.write_text(md, encoding="utf-8")
                file_count += 1

        # 독립 메시지 파일 작성
        for msg in standalone:
            md = self._format_thread([msg], channel_name)
            if md:
                ts_num = msg.get("ts", "0").replace(".", "")
                fpath = ch_dir / f"msg_{ts_num}.md"
                fpath.write_text(md, encoding="utf-8")
                file_count += 1

        thread_count = len(thread_map)
        print(f"  {channel_name}: {msg_count}메시지 / {thread_count}스레드 / {file_count}파일")

        return {"messages": msg_count, "threads": thread_count, "files": file_count}

    def collect_all(self, verbose: bool = True) -> dict:
        """
        전체 코어 채널 수집 (증분)

        Returns: {channel: stats, ...}
        """
        vault = self.config.paths.resolved("vault")
        output_dir = vault / self.config.paths.obsidian_sources / "slack"
        output_dir.mkdir(parents=True, exist_ok=True)

        # 상태 파일
        project_root = Path(__file__).parent.parent.parent
        state_path = project_root / self.config.paths.slack_state
        state = self._load_state(state_path)

        results = {}
        channels = self.config.slack.core_channels

        if verbose:
            print(f"=== Slack 수집 시작 ===")
            print(f"채널: {len(channels)}개")

        for ch_spec in channels:
            if isinstance(ch_spec, dict):
                ch_name = ch_spec.get("name", "")
            else:
                ch_name = str(ch_spec)

            if not ch_name:
                continue

            oldest = state.get(ch_name)  # 이전 수집 타임스탬프
            stats = self.collect_channel(
                channel_name=ch_name,
                output_dir=output_dir,
                oldest=oldest,
                thread_merge=self.config.slack.thread_merge,
                max_messages=self.config.slack.max_messages_per_channel,
            )

            # 상태 업데이트 (가장 최근 메시지 타임스탬프)
            if stats["messages"] > 0:
                state[ch_name] = str(time.time())

            results[ch_name] = stats

        # 상태 저장
        self._save_state(state_path, state)

        if verbose:
            total_msgs = sum(r["messages"] for r in results.values())
            total_files = sum(r["files"] for r in results.values())
            print(f"\n=== Slack 수집 완료 ===")
            print(f"총 메시지: {total_msgs}, 총 파일: {total_files}")

        return results
