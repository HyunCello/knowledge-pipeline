"""
test_ingest.py — SlackCollector / LinearCollector / NotionCollector 단위테스트 (API mock, 증분 로직, 스레드 병합)
"""
import json
import pytest
from pathlib import Path
from unittest.mock import MagicMock, patch, PropertyMock
from datetime import datetime

from hyuncello_kg.ingest.base import SourceRecord


# ══════════════════════════════════════
# SlackCollector 테스트
# ══════════════════════════════════════

class TestSlackCollector:
    """hyuncello_kg.ingest.slack_collector 모듈 테스트"""

    def _make_collector(self, source_cfg=None, ingest_cfg=None):
        """BaseCollector 상속 SlackCollector 인스턴스 생성 (API mock)"""
        from hyuncello_kg.ingest.slack_collector import SlackCollector

        source_cfg = source_cfg or {}
        ingest_cfg = ingest_cfg or {"dry_run": True}

        with patch.object(SlackCollector, "_state_path", return_value=Path("/tmp/test_slack_state.json")):
            c = SlackCollector(source_cfg, ingest_cfg)
        c._user_map = None  # 캐시 리셋
        return c

    def _mock_api(self, collector, **kwargs):
        """SlackAPI mock 주입"""
        mock_api = MagicMock()
        for k, v in kwargs.items():
            getattr(mock_api, k).return_value = v if not isinstance(v, Exception) else None
            if isinstance(v, Exception):
                getattr(mock_api, k).side_effect = v
        collector.api = mock_api
        return mock_api

    # ── _format_thread 테스트 ──

    def test_format_thread_with_replies(self, sample_slack_messages, mock_user_map):
        """스레드 포맷: 부모 + 답글 → MD"""
        collector = self._make_collector()
        collector._user_map = mock_user_map

        thread_msgs = sample_slack_messages[:2]
        result = collector._format_thread(thread_msgs, "0_arobot_sw2")

        assert "# [0_arobot_sw2]" in result
        assert "김유현" in result
        assert "하비" in result
        assert "## 답글" in result
        assert "SW2 스프린트" in result

    def test_format_thread_standalone(self, sample_slack_messages, mock_user_map):
        """독립 메시지 포맷 (답글 없음)"""
        collector = self._make_collector()
        collector._user_map = mock_user_map

        standalone = [sample_slack_messages[2]]
        result = collector._format_thread(standalone, "general")

        assert "# [general]" in result
        assert "옵저버" in result
        assert "독립 메시지" in result
        assert "## 답글" not in result

    def test_format_thread_empty(self, mock_user_map):
        """빈 메시지 리스트 → 빈 문자열"""
        collector = self._make_collector()
        collector._user_map = mock_user_map

        result = collector._format_thread([], "channel")
        assert result == ""

    # ── 스레드 그룹화 로직 테스트 ──

    def test_thread_grouping_logic(self, sample_slack_messages):
        """thread_ts 기반 스레드 분리 로직 검증"""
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

        assert len(thread_map) == 1
        assert len(thread_map["1700000000.000001"]) == 2
        assert len(standalone) == 1

    # ── _fetch_target 테스트 (API mock) ──

    def test_fetch_target_with_mock_api(self, sample_slack_messages, mock_user_map):
        """mock SlackAPI로 _fetch_target 동작 검증"""
        collector = self._make_collector(source_cfg={"channels": [{"name": "test-channel"}]})
        mock_api = MagicMock()
        mock_api.get_channel_id.return_value = "C12345"
        mock_api.get_messages.return_value = sample_slack_messages
        mock_api.get_user_map.return_value = mock_user_map
        collector.api = mock_api
        collector._user_map = mock_user_map

        records = collector._fetch_target({"name": "test-channel"}, since=None, until=None)

        # 3 메시지 → 1 스레드(2개) + 1 독립
        assert len(records) == 2
        assert records[0].type == "thread"
        assert records[0].metadata["channel"] == "test-channel"
        assert records[1].type == "message"

    def test_fetch_target_channel_not_found(self):
        """채널을 찾을 수 없을 때 → RuntimeError"""
        collector = self._make_collector()
        mock_api = MagicMock()
        mock_api.get_channel_id.return_value = None
        collector.api = mock_api

        with pytest.raises(RuntimeError, match="찾을 수 없음"):
            collector._fetch_target({"name": "nonexistent"}, since=None, until=None)

    def test_fetch_target_no_messages(self, mock_user_map):
        """채널에 새 메시지가 없을 때 → 빈 리스트"""
        collector = self._make_collector()
        mock_api = MagicMock()
        mock_api.get_channel_id.return_value = "C12345"
        mock_api.get_messages.return_value = []
        collector.api = mock_api
        collector._user_map = mock_user_map

        records = collector._fetch_target({"name": "empty-channel"}, since=None, until=None)
        assert records == []

    def test_fetch_target_incremental(self, sample_slack_messages, mock_user_map):
        """증분 수집: state에서 last_cursor 사용"""
        collector = self._make_collector()
        mock_api = MagicMock()
        mock_api.get_channel_id.return_value = "C12345"
        mock_api.get_messages.return_value = sample_slack_messages
        mock_api.get_user_map.return_value = mock_user_map
        collector.api = mock_api
        collector._user_map = mock_user_map

        # state에 이전 커서값 설정
        collector.state = {"test-channel": {"last_cursor": "1700000000.000001"}}

        records = collector._fetch_target({"name": "test-channel"}, since=None, until=None)
        # get_messages가 oldest 파라미터와 함께 호출됨
        mock_api.get_messages.assert_called_once_with("C12345", oldest="1700000000.000001", latest=None)

    def test_fetch_target_max_messages(self, mock_user_map):
        """max_messages_per_channel 제한 적용"""
        many_messages = [
            {"ts": f"170000000{i}.000001", "user": "U001", "text": f"msg {i}"}
            for i in range(100)
        ]

        collector = self._make_collector(source_cfg={"channels": [{"name": "test-channel"}], "max_messages_per_channel": 10})
        mock_api = MagicMock()
        mock_api.get_channel_id.return_value = "C12345"
        mock_api.get_messages.return_value = many_messages
        mock_api.get_user_map.return_value = mock_user_map
        collector.api = mock_api
        collector._user_map = mock_user_map

        records = collector._fetch_target({"name": "test-channel"}, since=None, until=None)
        # 100개 메시지 → 10개로 제한 → 모두 standalone (thread_ts 없음)
        assert len(records) == 10

    # ── _record_to_md 테스트 ──

    def test_record_to_md_thread(self):
        """스레드 → MD 파일 경로/내용"""
        collector = self._make_collector()
        record = SourceRecord(
            id="C123:1700000000.000001",
            source="slack",
            type="thread",
            content="# [ch] author",
            cursor_value="1700000000.000001",
            metadata={"channel": "test-channel", "thread_ts": "1700000000.000001"},
        )
        rel_path, content = collector._record_to_md(record)
        assert rel_path == "test-channel/thread_1700000000000001.md"
        assert content == "# [ch] author"

    def test_record_to_md_message(self):
        """독립 메시지 → MD 파일 경로"""
        collector = self._make_collector()
        record = SourceRecord(
            id="C123:1700000002.000003",
            source="slack",
            type="message",
            content="# [ch] author",
            cursor_value="1700000002.000003",
            metadata={"channel": "general", "ts": "1700000002.000003"},
        )
        rel_path, _ = collector._record_to_md(record)
        assert rel_path == "general/msg_1700000002000003.md"

    # ── _to_slack_ts 테스트 ──

    def test_to_slack_ts_iso(self):
        """ISO → Unix 타임스탬프 변환"""
        from hyuncello_kg.ingest.slack_collector import SlackCollector
        result = SlackCollector._to_slack_ts("2026-06-08T00:00:00+00:00")
        # Unix 타임스탬프 문자열
        assert float(result) > 0

    def test_to_slack_ts_none(self):
        """None → None"""
        from hyuncello_kg.ingest.slack_collector import SlackCollector
        assert SlackCollector._to_slack_ts(None) is None

    def test_to_slack_ts_already_unix(self):
        """이미 Unix 타임스탬프인 경우 그대로 반환"""
        from hyuncello_kg.ingest.slack_collector import SlackCollector
        result = SlackCollector._to_slack_ts("1700000000.000001")
        assert result == "1700000000.000001"

    # ── _get_targets 테스트 ──

    def test_get_targets(self):
        """설정에서 채널 목록 읽기"""
        collector = self._make_collector(source_cfg={"channels": [{"name": "ch1"}, {"name": "ch2"}]})
        targets = collector._get_targets()
        assert len(targets) == 2


# ══════════════════════════════════════
# LinearCollector 테스트
# ══════════════════════════════════════

class TestLinearCollector:
    """hyuncello_kg.ingest.linear_collector 모듈 테스트"""

    def _make_collector(self, source_cfg=None, ingest_cfg=None):
        from hyuncello_kg.ingest.linear_collector import LinearCollector

        source_cfg = source_cfg or {}
        ingest_cfg = ingest_cfg or {"dry_run": True}

        with patch.object(LinearCollector, "_state_path", return_value=Path("/tmp/test_linear_state.json")):
            c = LinearCollector(source_cfg, ingest_cfg)
        return c

    # ── _format_issue 테스트 ──

    def test_format_issue_basic(self):
        """이슈 기본 포맷"""
        collector = self._make_collector()
        issue = {
            "id": "uuid-1",
            "identifier": "SW2-105",
            "title": "테스트 이슈",
            "state": {"name": "In Progress"},
            "assignee": {"name": "김유현"},
            "priority": 2,
            "labels": {"nodes": [{"name": "bug"}, {"name": "urgent"}]},
            "project": {"name": "ALICE DAIM"},
            "createdAt": "2026-06-01T00:00:00Z",
            "updatedAt": "2026-06-08T00:00:00Z",
            "description": "이슈 설명입니다",
        }

        result = collector._format_issue(issue, [], True)
        assert "# SW2-105 | 테스트 이슈" in result
        assert "In Progress" in result
        assert "김유현" in result
        assert "High" in result
        assert "bug, urgent" in result
        assert "이슈 설명입니다" in result

    def test_format_issue_with_comments(self):
        """이슈 + 댓글 포맷"""
        collector = self._make_collector()
        issue = {
            "id": "uuid-2",
            "identifier": "SW2-106",
            "title": "댓글 있는 이슈",
            "state": {"name": "Done"},
            "assignee": {"name": "하비"},
            "priority": 3,
            "labels": {"nodes": []},
            "project": {},
            "createdAt": "2026-06-01T00:00:00Z",
            "updatedAt": "2026-06-08T00:00:00Z",
            "description": "",
        }
        comments = [
            {"user": {"name": "김유현"}, "createdAt": "2026-06-05T10:00:00Z", "body": "확인했습니다"},
            {"user": {"name": "하비"}, "createdAt": "2026-06-06T11:00:00Z", "body": "수정 완료"},
        ]

        result = collector._format_issue(issue, comments, True)
        assert "## 댓글" in result
        assert "김유현" in result
        assert "확인했습니다" in result
        assert "하비" in result
        assert "수정 완료" in result

    def test_format_issue_no_description(self):
        """설명 없는 이슈 → 설명 섹션 생략"""
        collector = self._make_collector()
        issue = {
            "id": "uuid-3",
            "identifier": "SW2-107",
            "title": "설명 없음",
            "state": {"name": "Todo"},
            "assignee": {},
            "priority": 0,
            "labels": {"nodes": []},
            "project": {},
            "createdAt": "2026-06-01T00:00:00Z",
            "updatedAt": "2026-06-08T00:00:00Z",
            "description": "",
        }

        result = collector._format_issue(issue, [], True)
        assert "## 설명" not in result

    # ── _record_to_md 테스트 ──

    def test_record_to_md(self):
        """SourceRecord → (경로, 마크다운)"""
        collector = self._make_collector()
        record = SourceRecord(
            id="SW2-105",
            source="linear",
            type="issue",
            content="# SW2-105 | 테스트",
            cursor_value="2026-06-08T00:00:00Z",
            metadata={"team": "SW2", "identifier": "SW2-105"},
        )
        rel_path, content = collector._record_to_md(record)
        assert rel_path == "SW2/SW2-105.md"
        assert "SW2-105" in content

    # ── _get_targets 테스트 ──

    def test_get_targets(self):
        """설정에서 팀 목록 읽기"""
        collector = self._make_collector(source_cfg={"teams": [{"key": "SW2"}, {"key": "ENG"}]})
        targets = collector._get_targets()
        assert len(targets) == 2

    # ── _fetch_target mock 테스트 ──

    def test_fetch_target_with_mock(self):
        """mock LinearAPI로 _fetch_target 동작 검증"""
        collector = self._make_collector(source_cfg={"teams": [{"key": "SW2", "id": "team-uuid-1"}]})

        mock_api = MagicMock()
        mock_api.get_team_id.return_value = "team-uuid-1"
        mock_api.iter_all_issues.return_value = iter([
            {
                "id": "uuid-1", "identifier": "SW2-100", "title": "이슈1",
                "state": {"name": "Todo"}, "assignee": {"name": "김유현"},
                "priority": 2, "labels": {"nodes": []}, "project": {},
                "createdAt": "2026-06-01T00:00:00Z", "updatedAt": "2026-06-08T00:00:00Z",
                "description": "내용1",
            },
            {
                "id": "uuid-2", "identifier": "SW2-101", "title": "이슈2",
                "state": {"name": "Done"}, "assignee": {},
                "priority": 3, "labels": {"nodes": []}, "project": {},
                "createdAt": "2026-06-02T00:00:00Z", "updatedAt": "2026-06-09T00:00:00Z",
                "description": "내용2",
            },
        ])
        mock_api.get_issue.return_value = {
            "comments": {"nodes": []},
        }
        collector.api = mock_api

        records = collector._fetch_target({"key": "SW2", "id": "team-uuid-1"}, since=None, until=None)
        assert len(records) == 2
        assert records[0].source == "linear"
        assert records[0].type == "issue"
        assert records[0].metadata["team"] == "SW2"

    def test_fetch_target_incremental(self):
        """증분: updatedAt 필터링"""
        collector = self._make_collector(source_cfg={"teams": [{"key": "SW2", "id": "team-uuid-1"}]})
        collector.state = {"SW2": {"last_cursor": "2026-06-08T12:00:00Z"}}

        mock_api = MagicMock()
        mock_api.get_team_id.return_value = "team-uuid-1"
        mock_api.iter_all_issues.return_value = iter([
            {
                "id": "uuid-1", "identifier": "SW2-100", "title": "이슈1",
                "state": {"name": "Todo"}, "assignee": {},
                "priority": 0, "labels": {"nodes": []}, "project": {},
                "createdAt": "2026-06-01T00:00:00Z", "updatedAt": "2026-06-07T00:00:00Z",
                "description": "오래된 이슈",
            },
            {
                "id": "uuid-2", "identifier": "SW2-101", "title": "이슈2",
                "state": {"name": "Done"}, "assignee": {},
                "priority": 0, "labels": {"nodes": []}, "project": {},
                "createdAt": "2026-06-02T00:00:00Z", "updatedAt": "2026-06-09T00:00:00Z",
                "description": "새 이슈",
            },
        ])
        collector.api = mock_api

        records = collector._fetch_target({"key": "SW2", "id": "team-uuid-1"}, since=None, until=None)
        # 오래된 이슈는 스킵, 새 이슈만 수집
        assert len(records) == 1
        assert records[0].id == "SW2-101"

    def test_fetch_target_no_key(self):
        """key 없는 타겟 → 빈 리스트"""
        collector = self._make_collector()
        records = collector._fetch_target({}, since=None, until=None)
        assert records == []

    # ── _get_team_id 캐시 테스트 ──

    def test_get_team_id_from_config(self):
        """config에서 직접 지정된 팀 ID"""
        collector = self._make_collector(source_cfg={"teams": [{"key": "SW2", "id": "team-uuid-1"}]})
        assert collector._get_team_id("SW2") == "team-uuid-1"

    # ── priority_map 테스트 ──

    def test_format_issue_priority_map(self):
        """우선순위 매핑 검증"""
        collector = self._make_collector()
        for priority_val, expected_name in [(0, "None"), (1, "Urgent"), (2, "High"), (3, "Medium"), (4, "Low")]:
            issue = {
                "id": "uuid", "identifier": "X-1", "title": "t",
                "state": {"name": "Todo"}, "assignee": {},
                "priority": priority_val, "labels": {"nodes": []}, "project": {},
                "createdAt": "", "updatedAt": "", "description": "",
            }
            result = collector._format_issue(issue, [], True)
            assert expected_name in result


# ══════════════════════════════════════
# NotionCollector 테스트
# ══════════════════════════════════════

class TestNotionCollector:
    """hyuncello_kg.ingest.notion_collector 모듈 테스트"""

    def _make_collector(self, source_cfg=None, ingest_cfg=None):
        from hyuncello_kg.ingest.notion_collector import NotionCollector

        source_cfg = source_cfg or {}
        ingest_cfg = ingest_cfg or {"dry_run": True}

        with patch.object(NotionCollector, "_state_path", return_value=Path("/tmp/test_notion_state.json")):
            c = NotionCollector(source_cfg, ingest_cfg)
        return c

    # ── _extract_title 테스트 ──

    def test_extract_title_from_properties(self):
        """속성에서 제목 추출"""
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        row = {
            "properties": {
                "이름": {
                    "type": "title",
                    "title": [{"plain_text": "테스트 페이지"}],
                }
            }
        }
        title = NotionCollector._extract_title(row)
        assert title == "테스트 페이지"

    def test_extract_title_from_top_level(self):
        """최상위 title 필드에서 추출"""
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        page = {
            "title": [{"plain_text": "최상위 제목"}],
        }
        title = NotionCollector._extract_title(page)
        assert title == "최상위 제목"

    def test_extract_title_string(self):
        """title이 문자열인 경우"""
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        page = {"title": "문자열 제목"}
        title = NotionCollector._extract_title(page)
        assert title == "문자열 제목"

    def test_extract_title_empty(self):
        """제목 없음 → 빈 문자열"""
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        page = {"properties": {}}
        title = NotionCollector._extract_title(page)
        assert title == ""

    # ── _property_to_str 테스트 ──

    def test_property_to_str_title(self):
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        result = NotionCollector._property_to_str({"type": "title", "title": [{"plain_text": "안녕"}]})
        assert result == "안녕"

    def test_property_to_str_rich_text(self):
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        result = NotionCollector._property_to_str({"type": "rich_text", "rich_text": [{"plain_text": "hello"}]})
        assert result == "hello"

    def test_property_to_str_select(self):
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        result = NotionCollector._property_to_str({"type": "select", "select": {"name": "Done"}})
        assert result == "Done"

    def test_property_to_str_multi_select(self):
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        result = NotionCollector._property_to_str({"type": "multi_select", "multi_select": [{"name": "A"}, {"name": "B"}]})
        assert result == "A, B"

    def test_property_to_str_date(self):
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        result = NotionCollector._property_to_str({"type": "date", "date": {"start": "2026-06-08", "end": ""}})
        assert result == "2026-06-08"

    def test_property_to_str_date_range(self):
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        result = NotionCollector._property_to_str({"type": "date", "date": {"start": "2026-06-01", "end": "2026-06-08"}})
        assert result == "2026-06-01~2026-06-08"

    def test_property_to_str_checkbox(self):
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        assert NotionCollector._property_to_str({"type": "checkbox", "checkbox": True}) == "✅"
        assert NotionCollector._property_to_str({"type": "checkbox", "checkbox": False}) == "☐"

    def test_property_to_str_number(self):
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        result = NotionCollector._property_to_str({"type": "number", "number": 42})
        assert result == "42"

    def test_property_to_str_url(self):
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        result = NotionCollector._property_to_str({"type": "url", "url": "https://example.com"})
        assert result == "https://example.com"

    def test_property_to_str_email(self):
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        result = NotionCollector._property_to_str({"type": "email", "email": "test@test.com"})
        assert result == "test@test.com"

    def test_property_to_str_unknown(self):
        from hyuncello_kg.ingest.notion_collector import NotionCollector
        result = NotionCollector._property_to_str({"type": "phone_number", "phone_number": "010-1234-5678"})
        assert result == ""

    # ── _row_to_md 테스트 ──

    def test_row_to_md(self):
        """DB 행 → 마크다운"""
        collector = self._make_collector()
        row = {
            "id": "page-uuid-1",
            "last_edited_time": "2026-06-08T12:00:00Z",
            "properties": {
                "이름": {
                    "type": "title",
                    "title": [{"plain_text": "테스트 행"}],
                },
                "상태": {
                    "type": "select",
                    "select": {"name": "진행중"},
                },
            },
        }
        result = collector._row_to_md(row, "프로젝트DB")
        assert "# 테스트 행" in result
        assert "프로젝트DB" in result
        assert "진행중" in result

    # ── _page_to_md 테스트 ──

    def test_page_to_md(self):
        """페이지 → 마크다운"""
        collector = self._make_collector()
        page = {
            "id": "page-uuid-2",
            "last_edited_time": "2026-06-08T12:00:00Z",
            "type": "page",
            "_markdown": "이것은 본문입니다.",
            "properties": {
                "제목": {
                    "type": "title",
                    "title": [{"plain_text": "테스트 페이지"}],
                }
            },
        }
        result = collector._page_to_md(page, "테스트 페이지")
        assert "# 테스트 페이지" in result
        assert "이것은 본문입니다." in result

    # ── _record_to_md 테스트 ──

    def test_record_to_md_db_row(self):
        """DB 행 레코드 → 경로"""
        collector = self._make_collector()
        record = SourceRecord(
            id="notion:db1:uuid1",
            source="notion",
            type="db_row",
            content="# 테스트",
            cursor_value="2026-06-08T00:00:00Z",
            metadata={"db_name": "프로젝트DB", "title": "테스트 행", "page_id": "uuid1"},
        )
        rel_path, content = collector._record_to_md(record)
        assert "프로젝트DB" in rel_path
        assert rel_path.endswith(".md")

    def test_record_to_md_page(self):
        """페이지 레코드 → 경로"""
        collector = self._make_collector()
        record = SourceRecord(
            id="notion:page:uuid2",
            source="notion",
            type="page",
            content="# 테스트 페이지",
            cursor_value="2026-06-08T00:00:00Z",
            metadata={"page_name": "테스트 페이지", "page_id": "uuid2"},
        )
        rel_path, _ = collector._record_to_md(record)
        assert "pages/" in rel_path

    # ── _get_targets 테스트 ──

    def test_get_targets(self):
        """databases + pages 타겟 결합"""
        collector = self._make_collector(source_cfg={
            "databases": [{"name": "db1", "id": "db-uuid-1"}],
            "pages": [{"name": "page1", "id": "page-uuid-1"}],
        })
        targets = collector._get_targets()
        assert len(targets) == 2
        assert targets[0]["_type"] == "database"
        assert targets[1]["_type"] == "page"

    # ── _fetch_target mock 테스트 ──

    def test_fetch_target_database(self):
        """mock NotionAPI로 DB 수집 검증"""
        collector = self._make_collector(source_cfg={"databases": [{"name": "테스트DB", "id": "db-uuid-1"}]})

        mock_api = MagicMock()
        mock_api.iter_database_rows.return_value = iter([
            {
                "id": "row-uuid-1",
                "last_edited_time": "2026-06-08T12:00:00Z",
                "properties": {
                    "이름": {"type": "title", "title": [{"plain_text": "행1"}]},
                },
            },
            {
                "id": "row-uuid-2",
                "last_edited_time": "2026-06-08T13:00:00Z",
                "properties": {
                    "이름": {"type": "title", "title": [{"plain_text": "행2"}]},
                },
            },
        ])
        collector.api = mock_api

        records = collector._fetch_target({"name": "테스트DB", "id": "db-uuid-1", "_type": "database"}, since=None, until=None)
        assert len(records) == 2
        assert records[0].type == "db_row"
        assert records[0].source == "notion"

    def test_fetch_target_page(self):
        """mock NotionAPI로 페이지 수집 검증"""
        collector = self._make_collector(source_cfg={"pages": [{"name": "테스트페이지", "id": "page-uuid-1"}]})

        mock_api = MagicMock()
        mock_api.get_page_with_children.return_value = {
            "id": "page-uuid-1",
            "last_edited_time": "2026-06-08T12:00:00Z",
            "type": "page",
            "_markdown": "본문 내용",
            "_children": [],
            "properties": {
                "title": {"type": "title", "title": [{"plain_text": "테스트페이지"}]},
            },
        }
        collector.api = mock_api

        records = collector._fetch_target({"name": "테스트페이지", "id": "page-uuid-1", "_type": "page"}, since=None, until=None)
        assert len(records) == 1
        assert records[0].type == "page"

    def test_fetch_target_no_id(self):
        """ID 없는 타겟 → RuntimeError"""
        collector = self._make_collector()
        with pytest.raises(RuntimeError, match="ID 없음"):
            collector._fetch_target({"name": "no-id", "_type": "database"}, since=None, until=None)

    # ── _fetch_database 증분 필터 테스트 ──

    def test_fetch_database_with_since(self):
        """since 필터가 DB 쿼리에 전달됨"""
        collector = self._make_collector()

        mock_api = MagicMock()
        mock_api.iter_database_rows.return_value = iter([])
        collector.api = mock_api

        collector._fetch_database("db-uuid-1", "테스트DB", since="2026-06-07T00:00:00Z", until=None)

        # iter_database_rows가 body와 함께 호출됨
        call_args = mock_api.iter_database_rows.call_args
        body = call_args[1].get("body") or call_args[0][1] if len(call_args[0]) > 1 else call_args[1].get("body")
        assert body is not None
        assert "filter" in body

    # ── validate_connection 테스트 ──

    def test_validate_connection_success(self):
        """연결 성공"""
        collector = self._make_collector()
        mock_api = MagicMock()
        mock_api.search.return_value = ([{"id": "x"}], None)
        collector.api = mock_api

        assert collector.validate_connection() is True

    def test_validate_connection_failure(self):
        """연결 실패"""
        collector = self._make_collector()
        mock_api = MagicMock()
        mock_api.search.side_effect = Exception("API 오류")
        collector.api = mock_api

        assert collector.validate_connection() is False
