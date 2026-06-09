"""
Ingest Base — 수집기 베이스 + 공통 데이터 모델
dlt/Airbyte 패턴 차용: SourceRecord, IngestResult, state 관리, 기간 필터, lag margin, 멱등성
"""
import json
import time
import logging
from abc import ABC, abstractmethod
from dataclasses import dataclass, field
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any

from ..common.config import get_config

logger = logging.getLogger("hyuncello_kg.ingest")


# ──────────────────────────────────────────────
# 데이터 모델
# ──────────────────────────────────────────────

@dataclass
class SourceRecord:
    """수집된 원본 레코드 — 소스 공통 표현"""
    id: str                      # 고유 식별자 (e.g. "SW2-105", "C123:1234567890.123")
    source: str                  # "slack" | "linear" | "notion"
    type: str                    # "message" | "thread" | "issue" | "page" | "db_row"
    content: str                 # 본문 텍스트 (마크다운)
    cursor_value: str            # 증분 커서값 (ts / updatedAt / last_edited_time)
    metadata: dict = field(default_factory=dict)   # 소스별 메타
    collected_at: str = ""       # ISO 포맷 수집 시각

    def __post_init__(self):
        if not self.collected_at:
            self.collected_at = datetime.now(timezone.utc).isoformat()


@dataclass
class IngestResult:
    """수집 결과 — 소스별 1개"""
    source: str
    collected: int = 0          # 수집된 항목 수
    skipped: int = 0            # 건너뛴 항목 (이미 있음 / 범위 밖)
    errors: int = 0             # 오류
    files_written: int = 0      # 생성된 MD 파일
    duration_s: float = 0.0     # 소요 시간
    details: dict = field(default_factory=dict)
    errors_detail: list = field(default_factory=list)  # [{target, error}, ...]

    @property
    def is_success(self) -> bool:
        return self.errors == 0

    def merge(self, other: "IngestResult") -> "IngestResult":
        """두 결과 병합"""
        return IngestResult(
            source=f"{self.source}+{other.source}",
            collected=self.collected + other.collected,
            skipped=self.skipped + other.skipped,
            errors=self.errors + other.errors,
            files_written=self.files_written + other.files_written,
            duration_s=self.duration_s + other.duration_s,
            errors_detail=self.errors_detail + other.errors_detail,
        )

    def summary(self) -> str:
        status = "✅" if self.is_success else "⚠️"
        lines = [
            f"{status} {self.source}: {self.collected} 수집 / {self.skipped} 건너뜀 / {self.errors} 오류 / {self.files_written} 파일 ({self.duration_s:.1f}s)"
        ]
        for e in self.errors_detail:
            lines.append(f"  ❌ {e.get('target', '?')}: {e.get('error', '?')}")
        return "\n".join(lines)


# ──────────────────────────────────────────────
# BaseCollector
# ──────────────────────────────────────────────

class BaseCollector(ABC):
    """
    수집기 베이스 — 증분/상태/기간필터/재시도/멱등성 공통 인프라

    하위 클래스가 구현해야 할 것:
    1. source_name: str — "slack" | "linear" | "notion"
    2. cursor_field: str — 증분 커서 필드명
    3. _fetch_target(target, since, until) → list[SourceRecord]
    4. _record_to_md(record) → (rel_path, markdown_content)
    """

    source_name: str = ""
    cursor_field: str = ""

    def __init__(self, source_cfg: dict, ingest_cfg: dict):
        self.cfg = source_cfg
        self.ingest_cfg = ingest_cfg
        self.config = get_config()
        self.state = self._load_state()
        self._dry_run = ingest_cfg.get("dry_run", False)

    # ── 하위 클래스 구현 ──

    @abstractmethod
    def _fetch_target(self, target: dict, since: str | None, until: str | None) -> list[SourceRecord]:
        """단일 타겟(채널/팀/DB) 수집 → SourceRecord 리스트"""
        ...

    @abstractmethod
    def _record_to_md(self, record: SourceRecord) -> tuple[str, str]:
        """SourceRecord → (상대경로, 마크다운 내용)"""
        ...

    # ── 공개 인터페이스 ──

    def collect(self, targets: list[dict] | None = None, since: str | None = None, until: str | None = None) -> IngestResult:
        """
        수집 실행 — 증분 + 기간필터 + lag margin + 예외 격리

        Args:
            targets: 수집 타겟 리스트. None이면 설정에서 읽음
            since: 시작 시각 (ISO / 상대시간 "7d" / None=증분)
            until: 종료 시각 (ISO / None=now)
        """
        start_time = time.time()
        result = IngestResult(source=self.source_name)

        # 타겟 결정
        if targets is None:
            targets = self._get_targets()
        if not targets:
            logger.info(f"[{self.source_name}] 수집 타겟 없음")
            result.duration_s = time.time() - start_time
            return result

        # since/until 파싱
        since_ts = self._resolve_since(since)
        until_ts = self._resolve_until(until)

        # lag margin 적용
        if since_ts:
            since_ts = self._apply_lag_margin(since_ts)

        logger.info(f"[{self.source_name}] 수집 시작: {len(targets)}개 타겟, since={since_ts}, until={until_ts}")

        # 타겟별 수집 (부분 실패 격리)
        for target in targets:
            try:
                records = self._fetch_target(target, since_ts, until_ts)
                for record in records:
                    self._process_record(record, result)
                    result.collected += 1
                # 상태 업데이트
                if records:
                    last_cursor = max(r.cursor_value for r in records)
                    self._update_state(target, last_cursor)
            except Exception as e:
                result.errors += 1
                target_name = self._target_name(target)
                result.errors_detail.append({"target": target_name, "error": str(e)})
                logger.error(f"[{self.source_name}] 타겟 {target_name} 수집 실패: {e}")

        # 상태 저장
        if not self._dry_run:
            self._save_state()

        result.duration_s = time.time() - start_time
        logger.info(result.summary())
        return result

    def validate_connection(self) -> bool:
        """연결 테스트 — 하위 클래스에서 오버라이드 가능"""
        try:
            self._fetch_target(self._get_targets()[0], since="9999-12-31", until=None)
            return True
        except Exception as e:
            logger.error(f"[{self.source_name}] 연결 실패: {e}")
            return False

    def reset_state(self):
        """증분 상태 초기화"""
        self.state = {}
        self._save_state()
        logger.info(f"[{self.source_name}] 상태 초기화 완료")

    # ── 상태 관리 ──

    def _load_state(self) -> dict:
        """수집 상태 로드 (타겟별 마지막 커서값)"""
        state_path = self._state_path()
        if state_path.exists():
            try:
                return json.loads(state_path.read_text(encoding="utf-8"))
            except Exception as e:
                logger.warning(f"상태 로드 실패: {e}")
        return {}

    def _save_state(self) -> None:
        """수집 상태 저장"""
        if self._dry_run:
            return
        state_path = self._state_path()
        state_path.parent.mkdir(parents=True, exist_ok=True)
        state_path.write_text(json.dumps(self.state, indent=2, ensure_ascii=False), encoding="utf-8")

    def _state_path(self) -> Path:
        """상태 파일 경로: data/{source_name}_state.json"""
        project_root = Path(__file__).parent.parent.parent
        return project_root / "data" / f"{self.source_name}_state.json"

    def _update_state(self, target: dict, cursor_value: str):
        """타겟별 마지막 커서 업데이트"""
        target_name = self._target_name(target)
        existing = self.state.get(target_name, {})
        existing["last_cursor"] = cursor_value
        existing["updated_at"] = datetime.now(timezone.utc).isoformat()
        existing["count"] = existing.get("count", 0) + 1
        self.state[target_name] = existing

    # ── 기간 필터 ──

    def _resolve_since(self, since: str | None) -> str | None:
        """since 파싱: ISO / 상대시간("7d", "30d") / None=증분"""
        if since is None:
            # 증분: state에서 마지막 커서
            return None  # 하위 클래스에서 처리
        return self._parse_time(since)

    def _resolve_until(self, until: str | None) -> str | None:
        """until 파싱"""
        if until is None:
            return None
        return self._parse_time(until)

    def _parse_time(self, value: str) -> str:
        """시간값 파싱: "7d" → 7일 전 ISO, "2026-05-01" → ISO"""
        now = datetime.now(timezone.utc)
        if value.endswith("d"):
            days = int(value[:-1])
            dt = now - timedelta(days=days)
            return dt.isoformat()
        if value.endswith("h"):
            hours = int(value[:-1])
            dt = now - timedelta(hours=hours)
            return dt.isoformat()
        # ISO 날짜 가정
        return value

    def _apply_lag_margin(self, since: str) -> str:
        """lag margin 적용 (기본 300초 = 5분)"""
        margin = self.ingest_cfg.get("lag_margin", 300)
        try:
            dt = datetime.fromisoformat(since.replace("Z", "+00:00"))
            dt = dt - timedelta(seconds=margin)
            return dt.isoformat()
        except (ValueError, AttributeError):
            return since

    # ── 파일 쓰기 ──

    def _process_record(self, record: SourceRecord, result: IngestResult):
        """레코드 처리 → MD 파일 작성"""
        if self._dry_run:
            return

        rel_path, content = self._record_to_md(record)
        if not content:
            result.skipped += 1
            return

        output_dir = self._output_dir()
        full_path = output_dir / rel_path
        full_path.parent.mkdir(parents=True, exist_ok=True)

        # 멱등성: 동일 ID면 덮어쓰기
        full_path.write_text(content, encoding="utf-8")
        result.files_written += 1

    def _output_dir(self) -> Path:
        """출력 루트: {vault}/wiki/sources/{source_name}/"""
        vault = self.config.paths.resolved("vault")
        return vault / self.config.paths.obsidian_sources / self.source_name

    # ── 유틸 ──

    def _get_targets(self) -> list[dict]:
        """설정에서 타겟 목록 읽기 — 하위 클래스에서 오버라이드"""
        return []

    @staticmethod
    def _target_name(target: dict) -> str:
        """타겟 식별자 추출"""
        return target.get("name") or target.get("key") or target.get("id") or str(target)
