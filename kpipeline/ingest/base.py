"""
Collector Base — 수집기 인터페이스
"""
from abc import ABC, abstractmethod


class BaseCollector(ABC):
    """데이터 수집기 베이스 클래스"""

    @abstractmethod
    def collect_all(self, verbose: bool = True) -> dict:
        """전체 수집 실행 (증분)"""
        ...

    @abstractmethod
    def collect_channel(self, channel: str, **kwargs) -> dict:
        """단일 채널/소스 수집"""
        ...
