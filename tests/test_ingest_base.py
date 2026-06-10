"""
test_ingest_base.py — SourceRecord, IngestResult, BaseCollector 단위테스트
"""
import json
import pytest
from pathlib import Path
from datetime import datetime, timedelta, timezone
from unittest.mock import patch, MagicMock

from hyuncello_kg.core.ingest.base import SourceRecord, IngestResult, BaseCollector


# ── SourceRecord 테스트 ──

class TestSourceRecord:
    """SourceRecord 데이터 모델 테스트"""

    def test_basic_creation(self):
        """기본 생성 + collected_at 자동 설정"""
        r = SourceRecord(
            id="SW2-105",
            source="linear",
            type="issue",
            content="이슈 내용",
            cursor_value="2026-06-08T00:00:00+00:00",
        )
        assert r.id == "SW2-105"
        assert r.source == "linear"
        assert r.type == "issue"
        assert r.content == "이슈 내용"
        assert r.cursor_value == "2026-06-08T00:00:00+00:00"
        assert r.metadata == {}
        assert r.collected_at  # 자동 설정됨

    def test_metadata_preserved(self):
        """메타데이터 보존"""
        r = SourceRecord(
            id="C123:1234567890.123",
            source="slack",
            type="message",
            content="메시지",
            cursor_value="1234567890.123",
            metadata={"channel": "general", "user": "U001"},
        )
        assert r.metadata["channel"] == "general"
        assert r.metadata["user"] == "U001"

    def test_collected_at_auto_set(self):
        """collected_at 자동 설정 (ISO 포맷)"""
        before = datetime.now(timezone.utc)
        r = SourceRecord(
            id="test", source="test", type="test",
            content="", cursor_value="0",
        )
        after = datetime.now(timezone.utc)
        # ISO 파싱 가능해야 함
        parsed = datetime.fromisoformat(r.collected_at)
        assert before <= parsed <= after

    def test_collected_at_not_overwritten(self):
        """명시적 collected_at이 있으면 덮어쓰지 않음"""
        r = SourceRecord(
            id="test", source="test", type="test",
            content="", cursor_value="0",
            collected_at="2025-01-01T00:00:00+00:00",
        )
        assert r.collected_at == "2025-01-01T00:00:00+00:00"

    def test_different_sources(self):
        """다양한 소스 타입"""
        for source in ["slack", "linear", "notion"]:
            r = SourceRecord(
                id="x", source=source, type="test",
                content="", cursor_value="0",
            )
            assert r.source == source


# ── IngestResult 테스트 ──

class TestIngestResult:
    """IngestResult 데이터 모델 테스트"""

    def test_default_values(self):
        """기본값 검증"""
        r = IngestResult(source="slack")
        assert r.source == "slack"
        assert r.collected == 0
        assert r.skipped == 0
        assert r.errors == 0
        assert r.files_written == 0
        assert r.duration_s == 0.0
        assert r.details == {}
        assert r.errors_detail == []

    def test_is_success_no_errors(self):
        """에러 없으면 성공"""
        r = IngestResult(source="slack", errors=0)
        assert r.is_success is True

    def test_is_success_with_errors(self):
        """에러 있으면 실패"""
        r = IngestResult(source="slack", errors=2)
        assert r.is_success is False

    def test_merge(self):
        """두 결과 병합"""
        r1 = IngestResult(source="slack", collected=10, skipped=2, errors=1, files_written=8, duration_s=5.0,
                          errors_detail=[{"target": "ch1", "error": "timeout"}])
        r2 = IngestResult(source="linear", collected=5, skipped=0, errors=0, files_written=5, duration_s=3.0)

        merged = r1.merge(r2)
        assert merged.source == "slack+linear"
        assert merged.collected == 15
        assert merged.skipped == 2
        assert merged.errors == 1
        assert merged.files_written == 13
        assert merged.duration_s == 8.0
        assert len(merged.errors_detail) == 1

    def test_merge_accumulates_errors(self):
        """병합 시 에러 상세 누적"""
        r1 = IngestResult(source="slack", errors=1,
                          errors_detail=[{"target": "a", "error": "e1"}])
        r2 = IngestResult(source="linear", errors=2,
                          errors_detail=[{"target": "b", "error": "e2"}, {"target": "c", "error": "e3"}])

        merged = r1.merge(r2)
        assert merged.errors == 3
        assert len(merged.errors_detail) == 3

    def test_summary_success(self):
        """성공 요약 문자열"""
        r = IngestResult(source="slack", collected=10, skipped=2, errors=0, files_written=8, duration_s=5.0)
        s = r.summary()
        assert "✅" in s
        assert "10 수집" in s
        assert "2 건너뜀" in s
        assert "0 오류" in s
        assert "8 파일" in s

    def test_summary_with_errors(self):
        """에러 포함 요약 문자열"""
        r = IngestResult(source="slack", collected=5, errors=1,
                         errors_detail=[{"target": "ch1", "error": "timeout"}])
        s = r.summary()
        assert "⚠️" in s
        assert "❌" in s
        assert "ch1" in s
        assert "timeout" in s


# ── BaseCollector 테스트 ──

class DummyCollector(BaseCollector):
    """테스트용 더미 수집기"""
    source_name = "dummy"
    cursor_field = "updated_at"

    def __init__(self, source_cfg=None, ingest_cfg=None):
        source_cfg = source_cfg or {}
        ingest_cfg = ingest_cfg or {}
        super().__init__(source_cfg, ingest_cfg)
        self._records = []
        self._md_outputs = []

    def _fetch_target(self, target, since=None, until=None):
        return self._records

    def _record_to_md(self, record):
        return (f"{record.id}.md", f"# {record.id}\n{record.content}")

    def _get_targets(self):
        return self.cfg.get("targets", [])

    # 테스트용 헬퍼
    def set_records(self, records):
        self._records = records


class TestBaseCollector:
    """BaseCollector 공통 인프라 테스트"""

    def test_init_loads_state(self, tmp_path, monkeypatch):
        """초기화 시 상태 로드"""
        state_path = tmp_path / "data" / "dummy_state.json"
        state_path.parent.mkdir(parents=True, exist_ok=True)
        state_path.write_text(json.dumps({"ch1": {"last_cursor": "100"}}))

        with patch.object(DummyCollector, "_state_path", return_value=state_path):
            c = DummyCollector()
            assert c.state.get("ch1", {}).get("last_cursor") == "100"

    def test_init_empty_state(self, tmp_path, monkeypatch):
        """상태 파일 없으면 빈 dict"""
        state_path = tmp_path / "nonexistent.json"
        with patch.object(DummyCollector, "_state_path", return_value=state_path):
            c = DummyCollector()
            assert c.state == {}

    def test_collect_no_targets(self, tmp_path, monkeypatch):
        """타겟 없으면 빈 결과"""
        state_path = tmp_path / "data" / "dummy_state.json"
        with patch.object(DummyCollector, "_state_path", return_value=state_path):
            c = DummyCollector(source_cfg={"targets": []})
            result = c.collect()
            assert result.collected == 0
            assert result.source == "dummy"

    def test_collect_with_records(self, tmp_path, monkeypatch):
        """레코드 수집 → 파일 작성"""
        state_path = tmp_path / "data" / "dummy_state.json"
        vault_dir = tmp_path / "vault"
        vault_dir.mkdir()
        sources_dir = vault_dir / "wiki" / "sources" / "dummy"
        sources_dir.mkdir(parents=True, exist_ok=True)

        records = [
            SourceRecord(id="r1", source="dummy", type="test", content="내용1", cursor_value="100"),
            SourceRecord(id="r2", source="dummy", type="test", content="내용2", cursor_value="200"),
        ]

        with patch.object(DummyCollector, "_state_path", return_value=state_path):
            c = DummyCollector(source_cfg={"targets": [{"name": "t1"}]})
            c._records = records

            # _output_dir을 mock
            with patch.object(DummyCollector, "_output_dir", return_value=sources_dir):
                result = c.collect(targets=[{"name": "t1"}])

            assert result.collected == 2
            assert result.files_written == 2
            assert result.is_success

    def test_collect_partial_failure(self, tmp_path, monkeypatch):
        """부분 실패 격리 — 한 타겟 실패해도 다른 타겟 계속"""
        state_path = tmp_path / "data" / "dummy_state.json"

        class FailCollector(BaseCollector):
            source_name = "fail"
            cursor_field = "ts"

            def __init__(self):
                super().__init__({}, {})
                self.call_count = 0

            def _fetch_target(self, target, since=None, until=None):
                self.call_count += 1
                if target.get("name") == "bad":
                    raise ConnectionError("API 오류")
                return [SourceRecord(id="ok1", source="fail", type="test", content="x", cursor_value="1")]

            def _record_to_md(self, record):
                return ("test.md", "# test")

            def _get_targets(self):
                return []

        with patch.object(FailCollector, "_state_path", return_value=state_path):
            c = FailCollector()
            result = c.collect(targets=[{"name": "bad"}, {"name": "good"}])
            assert result.errors == 1
            assert result.collected == 1
            assert not result.is_success

    def test_dry_run(self, tmp_path, monkeypatch):
        """dry_run 모드에서는 파일 작성 안함"""
        state_path = tmp_path / "data" / "dummy_state.json"
        vault_dir = tmp_path / "vault"
        sources_dir = vault_dir / "wiki" / "sources" / "dummy"

        records = [
            SourceRecord(id="r1", source="dummy", type="test", content="x", cursor_value="1"),
        ]

        with patch.object(DummyCollector, "_state_path", return_value=state_path):
            c = DummyCollector(source_cfg={"targets": [{"name": "t1"}]}, ingest_cfg={"dry_run": True})
            c._records = records

            with patch.object(DummyCollector, "_output_dir", return_value=sources_dir):
                result = c.collect(targets=[{"name": "t1"}])

            assert result.collected == 1
            assert result.files_written == 0  # dry_run이므로 파일 미작성

    def test_reset_state(self, tmp_path, monkeypatch):
        """상태 초기화"""
        state_path = tmp_path / "data" / "dummy_state.json"
        state_path.parent.mkdir(parents=True, exist_ok=True)
        state_path.write_text(json.dumps({"ch1": {"last_cursor": "100"}}))

        with patch.object(DummyCollector, "_state_path", return_value=state_path):
            c = DummyCollector()
            assert c.state != {}
            c.reset_state()
            assert c.state == {}

    def test_parse_time_days(self):
        """상대시간 '7d' 파싱"""
        c = DummyCollector.__new__(DummyCollector)
        result = c._parse_time("7d")
        # ISO 파싱 가능해야 함
        dt = datetime.fromisoformat(result)
        expected = datetime.now(timezone.utc) - timedelta(days=7)
        # 1초 이내 차이
        assert abs((dt - expected).total_seconds()) < 2

    def test_parse_time_hours(self):
        """상대시간 '3h' 파싱"""
        c = DummyCollector.__new__(DummyCollector)
        result = c._parse_time("3h")
        dt = datetime.fromisoformat(result)
        expected = datetime.now(timezone.utc) - timedelta(hours=3)
        assert abs((dt - expected).total_seconds()) < 2

    def test_parse_time_iso(self):
        """ISO 날짜 그대로 반환"""
        c = DummyCollector.__new__(DummyCollector)
        iso = "2026-05-01T00:00:00+00:00"
        assert c._parse_time(iso) == iso

    def test_apply_lag_margin(self):
        """lag margin 적용 (기본 300초)"""
        c = DummyCollector.__new__(DummyCollector)
        c.ingest_cfg = {"lag_margin": 300}
        since = "2026-06-08T12:00:00+00:00"
        result = c._apply_lag_margin(since)
        dt = datetime.fromisoformat(result)
        expected = datetime(2026, 6, 8, 11, 55, 0, tzinfo=timezone.utc)
        assert dt == expected

    def test_apply_lag_margin_custom(self):
        """커스텀 lag margin"""
        c = DummyCollector.__new__(DummyCollector)
        c.ingest_cfg = {"lag_margin": 600}
        since = "2026-06-08T12:00:00+00:00"
        result = c._apply_lag_margin(since)
        dt = datetime.fromisoformat(result)
        expected = datetime(2026, 6, 8, 11, 50, 0, tzinfo=timezone.utc)
        assert dt == expected

    def test_target_name(self):
        """_target_name — name, key, id, str 순서"""
        assert DummyCollector._target_name({"name": "ch1"}) == "ch1"
        assert DummyCollector._target_name({"key": "K1"}) == "K1"
        assert DummyCollector._target_name({"id": "ID1"}) == "ID1"
        assert DummyCollector._target_name({}) == "{}"

    def test_update_state(self, tmp_path):
        """상태 업데이트 — count 증가"""
        state_path = tmp_path / "data" / "dummy_state.json"
        with patch.object(DummyCollector, "_state_path", return_value=state_path):
            c = DummyCollector()
            target = {"name": "ch1"}
            c._update_state(target, "100")
            assert c.state["ch1"]["last_cursor"] == "100"
            assert c.state["ch1"]["count"] == 1

            c._update_state(target, "200")
            assert c.state["ch1"]["last_cursor"] == "200"
            assert c.state["ch1"]["count"] == 2

    def test_save_and_load_state(self, tmp_path):
        """상태 저장 후 재로드"""
        state_path = tmp_path / "data" / "dummy_state.json"
        with patch.object(DummyCollector, "_state_path", return_value=state_path):
            c = DummyCollector()
            c.state = {"ch1": {"last_cursor": "999", "count": 5}}
            c._save_state()

        # 새 인스턴스에서 로드
        with patch.object(DummyCollector, "_state_path", return_value=state_path):
            c2 = DummyCollector()
            assert c2.state["ch1"]["last_cursor"] == "999"
            assert c2.state["ch1"]["count"] == 5

    def test_resolve_since_none(self):
        """since=None → None 반환 (증분: 하위 클래스에서 처리)"""
        c = DummyCollector.__new__(DummyCollector)
        assert c._resolve_since(None) is None

    def test_resolve_since_relative(self):
        """since='7d' → ISO 문자열"""
        c = DummyCollector.__new__(DummyCollector)
        result = c._resolve_since("7d")
        # ISO 파싱 가능
        datetime.fromisoformat(result)

    def test_resolve_until_none(self):
        """until=None → None"""
        c = DummyCollector.__new__(DummyCollector)
        assert c._resolve_until(None) is None

    def test_resolve_until_relative(self):
        """until='3h' → ISO 문자열"""
        c = DummyCollector.__new__(DummyCollector)
        result = c._resolve_until("3h")
        datetime.fromisoformat(result)

    def test_process_record_empty_content(self, tmp_path):
        """빈 content → 스킵"""
        state_path = tmp_path / "data" / "dummy_state.json"

        class SkipCollector(BaseCollector):
            source_name = "skip"
            cursor_field = "ts"

            def _fetch_target(self, target, since=None, until=None):
                return []

            def _record_to_md(self, record):
                return ("test.md", "")  # 빈 content

            def _get_targets(self):
                return []

        with patch.object(SkipCollector, "_state_path", return_value=state_path):
            c = SkipCollector({}, {})
            result = IngestResult(source="skip")
            record = SourceRecord(id="r1", source="skip", type="test", content="", cursor_value="1")
            c._process_record(record, result)
            assert result.skipped == 1
            assert result.files_written == 0
