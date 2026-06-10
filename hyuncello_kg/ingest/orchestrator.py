"""
Ingest Orchestrator — 소스별 Collector 병렬 실행 + 결과 취합
"""
import logging
import time
from dataclasses import dataclass, field, asdict
from typing import Any
from .base import IngestResult

logger = logging.getLogger("hyuncello_kg.ingest")

# 지원 소스 → Collector 클래스 매핑
SOURCE_COLLECTORS: dict[str, str] = {
    "slack": "SlackCollector",
    "linear": "LinearCollector",
    "notion": "NotionCollector",
}


class Orchestrator:
    """수집 오케스트레이터 — 소스별 Collector 실행 + 결과 취합"""

    def __init__(self, config=None):
        self.config = config  # Config 객체
        self._collectors: dict[str, Any] = {}

    def _get_collector(self, source: str) -> Any:
        """소스별 Collector 인스턴스 (지연 생성 + 캐시)"""
        if source in self._collectors:
            return self._collectors[source]

        if source == "slack":
            from .slack_collector import SlackCollector
            cfg = self._source_cfg("slack")
            ingest_cfg = self._ingest_cfg()
            collector = SlackCollector(cfg, ingest_cfg)
        elif source == "linear":
            from .linear_collector import LinearCollector
            cfg = self._source_cfg("linear")
            ingest_cfg = self._ingest_cfg()
            collector = LinearCollector(cfg, ingest_cfg)
        elif source == "notion":
            from .notion_collector import NotionCollector
            cfg = self._source_cfg("notion")
            ingest_cfg = self._ingest_cfg()
            collector = NotionCollector(cfg, ingest_cfg)
        else:
            raise ValueError(f"알 수 없는 소스: {source}")

        self._collectors[source] = collector
        return collector

    def _source_cfg(self, source: str) -> dict:
        """소스별 설정 dict 반환"""
        cfg_map = {
            "slack": self.config.source_slack,
            "linear": self.config.source_linear,
            "notion": self.config.source_notion,
        }
        obj = cfg_map.get(source)
        if obj is None:
            return {}
        # dataclass → dict
        return asdict(obj)

    def _ingest_cfg(self) -> dict:
        """ingest 공통 설정 dict"""
        return asdict(self.config.ingest)

    def run(
        self,
        sources: list[str] | None = None,
        since: str | None = None,
        until: str | None = None,
        targets_override: dict[str, list[dict]] | None = None,
        dry_run: bool = False,
        reset_sources: list[str] | None = None,
    ) -> dict[str, IngestResult]:
        """
        수집 실행

        Args:
            sources: 실행할 소스 리스트. None이면 설정에서 enabled=True인 소스 전체
            since: 시작 시각 (ISO / 상대시간)
            until: 종료 시각
            targets_override: 소스별 타겟 오버라이드 {"slack": [{"name": "0_arobot_sw2"}]}
            dry_run: 실제 파일 쓰지 않음
            reset_sources: 상태 초기화할 소스 리스트
        """
        # 실행 소스 결정
        if sources is None:
            sources = self._enabled_sources()
        if not sources:
            logger.info("실행할 소스 없음")
            return {}

        # 상태 초기화
        if reset_sources:
            for src in reset_sources:
                try:
                    c = self._get_collector(src)
                    c.reset_state()
                except Exception as e:
                    logger.error(f"[{src}] 상태 초기화 실패: {e}")

        # dry_run 오버라이드
        if dry_run:
            for src in sources:
                try:
                    c = self._get_collector(src)
                    c._dry_run = True
                except Exception:
                    pass

        # 소스별 수집 (부분 실패 격리)
        results: dict[str, IngestResult] = {}
        for source in sources:
            logger.info(f"=== [{source}] 수집 시작 ===")
            try:
                collector = self._get_collector(source)
                targets = None
                if targets_override and source in targets_override:
                    targets = targets_override[source]
                result = collector.collect(targets=targets, since=since, until=until)
                results[source] = result
            except Exception as e:
                logger.error(f"[{source}] 수집 실패: {e}")
                results[source] = IngestResult(
                    source=source,
                    errors=1,
                    errors_detail=[{"target": source, "error": str(e)}],
                )

        return results

    def test_connection(self, source: str) -> bool:
        """특정 소스 연결 테스트"""
        try:
            collector = self._get_collector(source)
            return collector.validate_connection()
        except Exception as e:
            logger.error(f"[{source}] 연결 테스트 실패: {e}")
            return False

    def get_status(self) -> dict[str, dict]:
        """소스별 상태 조회"""
        status = {}
        for source in SOURCE_COLLECTORS:
            try:
                collector = self._get_collector(source)
                status[source] = collector.state
            except Exception:
                status[source] = {"error": "collector init failed"}
        return status

    def _enabled_sources(self) -> list[str]:
        """활성화된 소스 목록"""
        enabled = []
        for source in SOURCE_COLLECTORS:
            cfg = self._source_cfg(source)
            if cfg.get("enabled", True):
                enabled.append(source)
        return enabled

    @staticmethod
    def print_report(results: dict[str, IngestResult]):
        """수집 결과 리포트 출력"""
        print("\n" + "=" * 50)
        print("INGEST REPORT")
        print("=" * 50)
        for source, result in results.items():
            print(result.summary())
        print("=" * 50)
        total_collected = sum(r.collected for r in results.values())
        total_errors = sum(r.errors for r in results.values())
        total_files = sum(r.files_written for r in results.values())
        print(f"TOTAL: {total_collected} 수집 / {total_errors} 오류 / {total_files} 파일")
