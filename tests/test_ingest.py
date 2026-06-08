"""
test_ingest.py — SlackCollector 단위테스트 (API mock, 증분 로직, 스레드 병합)
"""
import json
import pytest
from pathlib import Path
from unittest.mock import MagicMock, patch, PropertyMock
from datetime import datetime


class TestSlackCollector:
    """kpipeline.ingest.slack_collector 모듈 테스트"""

    # ── _format_thread 테스트 ──

    def test_format_thread_with_replies(self, sample_slack_messages, mock_user_map):
        """스레드 포맷: 부모 + 답글 → MD"""
        from kpipeline.ingest.slack_collector import SlackCollector

        collector = SlackCollector.__new__(SlackCollector)
        collector.user_map = mock_user_map

        # thread_ts가 같은 메시지들 (부모 + 답글)
        thread_msgs = sample_slack_messages[:2]
        result = collector._format_thread(thread_msgs, "0_arobot_sw2")

        assert "# [0_arobot_sw2]" in result
        assert "김유현" in result
        assert "하비" in result
        assert "## 답글" in result
        assert "SW2 스프린트" in result

    def test_format_thread_standalone(self, sample_slack_messages, mock_user_map):
        """독립 메시지 포맷 (답글 없음)"""
        from kpipeline.ingest.slack_collector import SlackCollector

        collector = SlackCollector.__new__(SlackCollector)
        collector.user_map = mock_user_map

        standalone = [sample_slack_messages[2]]
        result = collector._format_thread(standalone, "general")

        assert "# [general]" in result
        assert "옵저버" in result
        assert "독립 메시지" in result
        # 답글 섹션 없음
        assert "## 답글" not in result

    def test_format_thread_empty(self, mock_user_map):
        """빈 메시지 리스트 → 빈 문자열"""
        from kpipeline.ingest.slack_collector import SlackCollector

        collector = SlackCollector.__new__(SlackCollector)
        collector.user_map = mock_user_map

        result = collector._format_thread([], "channel")
        assert result == ""

    # ── 스레드 그룹화 로직 테스트 ──

    def test_thread_grouping_logic(self, sample_slack_messages):
        """thread_ts 기반 스레드 분리 로직 검증"""
        # thread_ts == ts → 부모
        # thread_ts != ts → 답글
        # thread_ts 없음 → standalone
        thread_map = {}
        standalone = []

        for msg in sample_slack_messages:
            thread_ts = msg.get("thread_ts")
            if thread_ts and thread_ts != msg.get("ts"):
                if thread_ts not in thread_map:
                    thread_map[thread_ts] = []
                thread_map[thread_ts].append(msg)
            elif thread_ts:
                if thread_ts not in thread_map:
                    thread_map[thread_ts] = []
                thread_map[thread_ts].insert(0, msg)
            else:
                standalone.append(msg)

        # thread_ts가 같은 2개 → 1개 스레드
        assert len(thread_map) == 1
        assert len(thread_map["1700000000.000001"]) == 2
        # 독립 메시지 1개
        assert len(standalone) == 1

    # ── 증분 로직 테스트 ──

    def test_load_state_existing(self, tmp_path):
        """기존 상태 파일 로드"""
        from kpipeline.ingest.slack_collector import SlackCollector

        collector = SlackCollector.__new__(SlackCollector)
        state_path = tmp_path / "slack_state.json"
        state_data = {"0_arobot_sw2": "1700000000.000001"}
        state_path.write_text(json.dumps(state_data))

        state = collector._load_state(state_path)
        assert state["0_arobot_sw2"] == "1700000000.000001"

    def test_load_state_missing(self, tmp_path):
        """상태 파일 없음 → 빈 dict"""
        from kpipeline.ingest.slack_collector import SlackCollector

        collector = SlackCollector.__new__(SlackCollector)
        state = collector._load_state(tmp_path / "nonexistent.json")
        assert state == {}

    def test_load_state_corrupt(self, tmp_path):
        """손상된 상태 파일 → 빈 dict"""
        from kpipeline.ingest.slack_collector import SlackCollector

        collector = SlackCollector.__new__(SlackCollector)
        state_path = tmp_path / "bad_state.json"
        state_path.write_text("{invalid json}")

        state = collector._load_state(state_path)
        assert state == {}

    def test_save_state(self, tmp_path):
        """상태 파일 저장"""
        from kpipeline.ingest.slack_collector import SlackCollector

        collector = SlackCollector.__new__(SlackCollector)
        state_path = tmp_path / "slack_state.json"
        state = {"channel-a": "1700000000.000001"}

        collector._save_state(state_path, state)
        loaded = json.loads(state_path.read_text())
        assert loaded["channel-a"] == "1700000000.000001"

    # ── collect_channel 단위테스트 (API mock) ──

    def test_collect_channel_with_mock_api(self, tmp_path, mock_user_map, sample_slack_messages):
        """mock SlackAPI로 collect_channel 동작 검증"""
        from kpipeline.ingest.slack_collector import SlackCollector

        # SlackCollector 인스턴스 (API mock)
        mock_api = MagicMock()
        mock_api.get_channel_id.return_value = "C12345"
        mock_api.get_messages.return_value = sample_slack_messages
        mock_api.get_user_map.return_value = mock_user_map

        collector = SlackCollector.__new__(SlackCollector)
        collector.api = mock_api
        collector.user_map = mock_user_map

        output_dir = tmp_path / "output"
        output_dir.mkdir()

        stats = collector.collect_channel(
            channel_name="test-channel",
            output_dir=output_dir,
            thread_merge=True,
        )

        # 3 메시지, 1 스레드(2개), 1 독립
        assert stats["messages"] == 3
        assert stats["threads"] == 1
        assert stats["files"] >= 2  # thread 1 + standalone 1

        # 파일이 실제로 생성되었는지
        channel_dir = output_dir / "test-channel"
        assert channel_dir.exists()
        md_files = list(channel_dir.glob("*.md"))
        assert len(md_files) >= 2

    def test_collect_channel_not_found(self, tmp_path, mock_user_map):
        """채널을 찾을 수 없을 때 → 0 stats"""
        from kpipeline.ingest.slack_collector import SlackCollector

        mock_api = MagicMock()
        mock_api.get_channel_id.return_value = None

        collector = SlackCollector.__new__(SlackCollector)
        collector.api = mock_api
        collector.user_map = mock_user_map

        output_dir = tmp_path / "output"
        output_dir.mkdir()

        stats = collector.collect_channel("nonexistent", output_dir)
        assert stats["messages"] == 0
        assert stats["threads"] == 0
        assert stats["files"] == 0

    def test_collect_channel_no_messages(self, tmp_path, mock_user_map):
        """채널에 새 메시지가 없을 때 → 0 stats"""
        from kpipeline.ingest.slack_collector import SlackCollector

        mock_api = MagicMock()
        mock_api.get_channel_id.return_value = "C12345"
        mock_api.get_messages.return_value = []

        collector = SlackCollector.__new__(SlackCollector)
        collector.api = mock_api
        collector.user_map = mock_user_map

        output_dir = tmp_path / "output"
        output_dir.mkdir()

        stats = collector.collect_channel("empty-channel", output_dir)
        assert stats["messages"] == 0

    def test_collect_channel_incremental(self, tmp_path, mock_user_map, sample_slack_messages):
        """증분 수집: oldest 파라미터 전달 확인"""
        from kpipeline.ingest.slack_collector import SlackCollector

        mock_api = MagicMock()
        mock_api.get_channel_id.return_value = "C12345"
        mock_api.get_messages.return_value = sample_slack_messages
        mock_api.get_user_map.return_value = mock_user_map

        collector = SlackCollector.__new__(SlackCollector)
        collector.api = mock_api
        collector.user_map = mock_user_map

        output_dir = tmp_path / "output"
        output_dir.mkdir()

        # oldest 전달
        collector.collect_channel("test-channel", output_dir, oldest="1700000000.000001")
        mock_api.get_messages.assert_called_once_with("C12345", oldest="1700000000.000001")

    # ── max_messages 제한 테스트 ──

    def test_collect_channel_max_messages(self, tmp_path, mock_user_map):
        """max_messages 제한 적용"""
        from kpipeline.ingest.slack_collector import SlackCollector

        many_messages = [
            {"ts": f"170000000{i}.000001", "user": "U001", "text": f"msg {i}"}
            for i in range(100)
        ]

        mock_api = MagicMock()
        mock_api.get_channel_id.return_value = "C12345"
        mock_api.get_messages.return_value = many_messages
        mock_api.get_user_map.return_value = mock_user_map

        collector = SlackCollector.__new__(SlackCollector)
        collector.api = mock_api
        collector.user_map = mock_user_map

        output_dir = tmp_path / "output"
        output_dir.mkdir()

        stats = collector.collect_channel("test-channel", output_dir, max_messages=10)
        assert stats["messages"] == 10
