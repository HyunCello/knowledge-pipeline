# 로드맵

## 완료

- ✅ Go 전면 재작성 (Python 모놀리식 → Go 코어 + Python NER)
- ✅ IngestPipeline: Chunk→KG+VDB 병렬 쓰기
- ✅ 3-way RRF 쿼리 (graph+keyword+vector)
- ✅ MeCab 화이트리스트 (NNP/NNG/SL만 통과) + heuristic Korean run min 3글자
- ✅ reindex 패키지 완전 삭제 (IngestPipeline이 병렬 쓰기로 대체)
- ✅ ResolveNodeID 3단계 (UUID→정확 description→부분 ILIKE)
- ✅ get-node --json 플래그 + description 검색
- ✅ nodeDescCache N+1 쿼리 해결
- ✅ provider.py Python 3.10 호환 + prefetch/alembic/kg_insert 실구현
- ✅ Slack ingest (메타데이터 직삽입)
- ✅ Linear ingest (이슈/코멘트/관계)
- ✅ Notion ingest (메타데이터만)

## TODO

- ⏳ Slack 본문 NER→triple 추출 (현재 메타데이터 직삽입만 완료)
- ⏳ 자동 사전 학습: GLiNER hits → auto_dict.jsonl 기록
- ⏳ 별칭 정규화 확장: AROBOT↔AeiROBOT 등 변형 자동 매핑
- ⏳ DuckDB 인덱스: nodes.description, edges.source_id/target_id
- ⏳ VDB 청크 품질 개선: Slack 97% 과대 점유 구조 개선
