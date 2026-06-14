# T5. Slack → KG LLM triple 추출 파이프라인

> 시작일: 2026-06-12
> 상태: ⏳ 진행 중

## 목표

Slack 메시지 → 3-tier NER + LLM triple → KG 삽입

## 배경

- 레거시 VDB에 Slack 229 chunks / KG 48 nodes 존재 (Python 기반)
- Go ingest로 재구축 필요
- Slack은 구조화 데이터가 아니므로 Linear/Notion과 달리 LLM triple 추출 필요
- xoxp- 유저토큰 사용 (봇토큰은 채널 0개 참여)

## 작업 항목

- [ ] `internal/ingest/slack_client.go` — Slack Web API 클라이언트
- [ ] `internal/ingest/slack_mapper.go` — 메시지→메타데이터 직삽입 매핑
- [ ] `internal/ingest/slack_ingest.go` — 오케스트레이터 (메타 직삽입 + 본문 NER→LLM triple)
- [ ] `llm_extract.go`에 triple 구조화 로직 추가
- [ ] `cmd/hyuncello-kg/ingest.go`에 slack 분기 추가
- [ ] `hyuncello-kg ingest --source slack` 실제 동작 확인
- [ ] 테스트 작성

## 진행 상황

### Phase 1: 기존 코드 분석 + Slack API 설계
- [ ] 기존 ingest 구조 파악 (notion/linear 참고)
- [ ] Slack API 엔드포인트 정리
- [ ] 데이터 모델 설계

## 결정 사항

(진행 중 기록)

## 이슈

(진행 중 기록)
