# 시작하기

5분 안에 hyuncello_kg를 설치하고 첫 쿼리를 실행한다.

## 전제조건

- Go 1.21+
- Neo4j 5+ (Docker) 또는 DuckDB (fallback)
- LLM API (GLM-5.2-Instant 호환 `/v1/chat/completions`)
- 임베딩 API (KURE-v1 호환 `/v1/embeddings`, 1024dim)

## 1. 빌드

```bash
cd ~/.hermes/plugins/hyuncello_kg
go build -o bin/hyuncello-kg ./cmd/hyuncello-kg/
```

## 2. 설정

`workspace/config.yaml`:

```yaml
db_path: "~/.hermes/plugins/hyuncello_kg/workspace/duckdb_kg.duckdb"

embedding:
  api_base: "https://llm.arobot4all.dev/v1"
  model: "KURE-v1"
  dimension: 1024

llm:
  api_base: "https://llm.arobot4all.dev/v1"
  model: "GLM-5.2-Instant"

neo4j:
  uri: "bolt://localhost:7687"
  username: "neo4j"
  password: ""  # NEO4J_PASSWORD env var
```

Resolver 설정은 `config/resolver.yaml` (커밋됨) + `config/resolver.local.yaml` (gitignored).

## 3. Ingest

```bash
# Slack raw 데이터 fetch (API 호출, raw에 저장)
hyuncello-kg ingest --source=slack --fetch-only

# Raw 데이터에서 추출 + KG 적재
hyuncello-kg ingest --source=slack --from-raw=latest

# 샘플링 (처음엔 200개만)
hyuncello-kg ingest --source=slack --from-raw=latest --limit=200

# 증분 (watermark 이후 새 메시지만)
hyuncello-kg ingest --source=slack --from-raw=latest --incremental
```

## 4. 쿼리

```bash
# 4-way RRF 검색
hyuncello-kg query "로봇 비전 파이프라인"

# 그래프 순회
hyuncello-kg hop "alice_vision" --depth 2

# 노드 조회
hyuncello-kg get-node "김유현"

# 통계
hyuncello-kg stats
```

## 5. Entity Resolution 리뷰

ingest 중 자동으로 결정된 동명이인 해결을 확인:

```bash
# pending 결정 목록
hyuncello-kg review list

# 결정 확정
hyuncello-kg review confirm <id>

# 결정 거부 (다음 ingest에서 별도 노드 생성)
hyuncello-kg review reject <id>
```

## 다음

- [guides/](guides/) — 특정 작업 수행 가이드
- [architecture/](architecture/) — 아키텍처 이해
- [reference/](reference/) — 스키마, CLI 레퍼런스
