# 파이프라인 작업 관리

## 완료

| ID | 작업 | 상태 |
|----|------|------|
| T1 | Obsidian 제거 (Go 전환) | ✅ 완료 |
| T2 | IngestPipeline 병렬 쓰기 (Chunk→KG+VDB) | ✅ 완료 |
| T3 | Linear ingest (이슈/코멘트/관계) | ✅ 완료 |
| T4 | Notion ingest (메타데이터) | ✅ 완료 |
| T5 | Slack ingest (메타데이터 직삽입) | ✅ 완료 |
| T6 | 3-way RRF 쿼리 파이프라인 | ✅ 완료 |
| T7 | provider.py 기능 완성 (kg_insert/prefetch/alembic) | ✅ 완료 |
| T8 | MeCab 화이트리스트 (NNP/NNG/SL) | ✅ 완료 |
| T9 | reindex 패키지 삭제 | ✅ 완료 |
| T10 | ResolveNodeID 3단계 + get-node --json | ✅ 완료 |

## 대기

| ID | 작업 | 상태 |
|----|------|------|
| T11 | Slack 본문 NER→triple 추출 | ⏳ 대기 |
| T12 | 자동 사전 학습 (GLiNER→auto_dict.jsonl) | ⏳ 대기 |
| T13 | DuckDB 인덱스 추가 | ⏳ 대기 |
| T14 | VDB 청크 품질 개선 (Slack 97% 과대) | ⏳ 대기 |
