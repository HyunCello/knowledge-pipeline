"""
Slack MD 인덱싱 실행 스크립트
백그라운드 실행용 — nohup python run_slack_index.py &
"""
import asyncio
import sys

from hyuncello_kg.index.slack_index import run_slack_index


async def main():
    print("🚀 Slack MD 인덱싱 시작", flush=True)
    result = await run_slack_index()
    print(f"\n{'='*60}", flush=True)
    print("최종 결과:", flush=True)
    for k, v in result.items():
        print(f"  {k}: {v}", flush=True)
    print("🎉 완료!", flush=True)


if __name__ == "__main__":
    asyncio.run(main())
