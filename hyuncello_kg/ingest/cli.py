"""
hyuncello_kg ingest CLI — Typer 기반
"""
import typer
import logging
from typing import Optional
from .orchestrator import Orchestrator
from ..common.config import get_config

app = typer.Typer(name="hyuncello_kg-ingest", help="데이터 수집 CLI")

# 로깅 설정
logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s [%(name)s] %(levelname)s: %(message)s",
    datefmt="%H:%M:%S",
)


@app.command()
def ingest(
    sources: Optional[list[str]] = typer.Option(None, "--source", "-s", help="수집할 소스 (slack/linear/notion). 복수 지정 가능"),
    since: Optional[str] = typer.Option(None, "--since", help="시작 시각 (ISO / '7d' / '30d')"),
    until: Optional[str] = typer.Option(None, "--until", help="종료 시각 (ISO)"),
    channels: Optional[str] = typer.Option(None, "--channels", help="Slack 채널 쉼표 구분 (소스 오버라이드)"),
    teams: Optional[str] = typer.Option(None, "--teams", help="Linear 팀 쉼표 구분 (소스 오버라이드)"),
    dbs: Optional[str] = typer.Option(None, "--dbs", help="Notion DB 쉼표 구분 (소스 오버라이드)"),
    dry_run: bool = typer.Option(False, "--dry-run", help="실제 파일 쓰지 않고 수집량만 출력"),
    reset: Optional[list[str]] = typer.Option(None, "--reset", help="증분 상태 초기화할 소스"),
    status: bool = typer.Option(False, "--status", help="소스별 상태 조회"),
    test_connection: Optional[str] = typer.Option(None, "--test-connection", help="특정 소스 연결 테스트"),
):
    """데이터 수집 실행"""
    config = get_config()
    orch = Orchestrator(config=config)

    # 상태 조회
    if status:
        state = orch.get_status()
        for source, data in state.items():
            typer.echo(f"\n=== {source} ===")
            for key, val in data.items():
                typer.echo(f"  {key}: {val}")
        raise typer.Exit()

    # 연결 테스트
    if test_connection:
        ok = orch.test_connection(test_connection)
        typer.echo(f"  {'✅' if ok else '❌'} {test_connection}: {'연결 성공' if ok else '연결 실패'}")
        raise typer.Exit(code=0 if ok else 1)

    # 타겟 오버라이드
    targets_override = {}
    if channels:
        ch_list = [{"name": c.strip()} for c in channels.split(",") if c.strip()]
        targets_override["slack"] = ch_list
    if teams:
        t_list = [{"key": t.strip()} for t in teams.split(",") if t.strip()]
        targets_override["linear"] = t_list
    if dbs:
        d_list = [{"name": d.strip()} for d in dbs.split(",") if d.strip()]
        targets_override["notion"] = d_list

    # 수집 실행
    results = orch.run(
        sources=sources,
        since=since,
        until=until,
        targets_override=targets_override or None,
        dry_run=dry_run,
        reset_sources=reset,
    )

    # 리포트
    Orchestrator.print_report(results)

    # 에러 있으면 exit code 1
    has_errors = any(not r.is_success for r in results.values())
    raise typer.Exit(code=1 if has_errors else 0)


def main():
    """엔트리포인트"""
    app()


if __name__ == "__main__":
    main()
