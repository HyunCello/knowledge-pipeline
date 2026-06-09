"""
Base API Client — 공통 인프라
재시도 + rate limit 대기 + 페이지네이션 템플릿
"""
import time
import logging
import httpx
from abc import ABC, abstractmethod
from typing import Any, Iterator
from .api import load_api_key

logger = logging.getLogger("hyuncello_kg")


class BaseAPIClient(ABC):
    """API 클라이언트 베이스"""

    BASE_URL: str = ""
    RATE_LIMIT_BUFFER: float = 0.5  # 요청 간 최소 대기

    def __init__(self, token_key: str, auth_type: str = "bearer", base_url: str | None = None):
        self.token = load_api_key(token_key)
        if not self.token:
            raise ValueError(f"API 키 '{token_key}'를 찾을 수 없습니다")
        self.auth_type = auth_type
        self.base_url = base_url or self.BASE_URL
        self._client: httpx.Client | None = None
        self._last_request_time: float = 0

    @property
    def client(self) -> httpx.Client:
        if self._client is None:
            self._client = httpx.Client(
                base_url=self.base_url,
                headers=self._get_headers(),
                timeout=30,
            )
        return self._client

    def _get_headers(self) -> dict[str, str]:
        if self.auth_type == "bare":
            return {"Authorization": self.token}
        return {"Authorization": f"Bearer {self.token}"}

    def _rate_limit_wait(self):
        """요청 간 최소 대기"""
        elapsed = time.time() - self._last_request_time
        if elapsed < self.RATE_LIMIT_BUFFER:
            time.sleep(self.RATE_LIMIT_BUFFER - elapsed)
        self._last_request_time = time.time()

    def request(self, method: str, path: str, max_retries: int = 3, backoff_base: float = 2.0, **kwargs) -> httpx.Response:
        """재시도 + rate limit 내장 HTTP 요청"""
        last_exc = None
        for attempt in range(max_retries):
            self._rate_limit_wait()
            try:
                resp = self.client.request(method, path, **kwargs)

                # Rate limit (429)
                if resp.status_code == 429:
                    retry_after = int(resp.headers.get("Retry-After", str(backoff_base ** attempt)))
                    logger.warning(f"Rate limited, waiting {retry_after}s (attempt {attempt+1}/{max_retries})")
                    time.sleep(retry_after)
                    continue

                # Server error (5xx)
                if resp.status_code >= 500:
                    wait = backoff_base ** attempt
                    logger.warning(f"Server error {resp.status_code}, retrying in {wait}s")
                    time.sleep(wait)
                    continue

                resp.raise_for_status()
                return resp

            except (httpx.ConnectError, httpx.TimeoutException) as e:
                last_exc = e
                wait = backoff_base ** attempt
                logger.warning(f"Connection error: {e}, retrying in {wait}s")
                time.sleep(wait)
                continue

        raise RuntimeError(f"API 요청 {max_retries}회 실패: {path}") from last_exc

    def close(self):
        if self._client:
            self._client.close()
            self._client = None

    def __enter__(self):
        return self

    def __exit__(self, *args):
        self.close()
