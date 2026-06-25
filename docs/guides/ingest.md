# Ingest 가이드

## Slack Ingest

### 1. Raw 데이터 fetch

```bash
# 전체 채널, 전체 메시지
hyuncello-kg ingest --source=slack --fetch-only

# 특정 채널만
hyuncello-kg ingest --source=slack --fetch-only --channel C1234567890

# 메시지 수 제한 (채널당)
hyuncello-kg ingest --source=slack --fetch-only --limit 1000
```

Raw 데이터는 `workspace/raw/slack/<timestamp>.json`에 저장된다.

### 2. Raw → KG 추출

```bash
# 최신 raw 데이터에서 추출
hyuncello-kg ingest --source=slack --from-raw=latest

# 특정 timestamp
hyuncello-kg ingest --source=slack --from-raw=20260624-140621

# 샘플링 (랜덤 N개 chunk만 LLM 추출)
hyuncello-kg ingest --source=slack --from-raw=latest --limit=200

# Dry-run (DB 쓰기 없이 추출만)
hyuncello-kg ingest --source=slack --from-raw=latest --dry-run
```

### 3. 증분

```bash
# 최초 풀 ingest (watermark 설정)
hyuncello-kg ingest --source=slack --from-raw=latest

# 이후 증분 (watermark 이후 새 메시지만)
hyuncello-kg ingest --source=slack --from-raw=latest --incremental
```

각 채널의 watermark는 Neo4j `ingest_state` 노드에 저장된다.

### 4. Entity Resolution 리뷰

```bash
hyuncello-kg review list
hyuncello-kg review confirm <id>
hyuncello-kg review reject <id>
hyuncello-kg review stats
```

## Linear Ingest

```bash
hyuncello-kg ingest --source=linear
hyuncello-kg ingest --source=linear --incremental
```

## Notion Ingest

```bash
hyuncello-kg ingest --source=notion
hyuncello-kg ingest --source=notion --database <database_id>
```

## RSS Ingest

```bash
hyuncello-kg ingest --source=rss --feed "https://blog.example.com/rss"
hyuncello-kg ingest --source=rss --opml "https://example.com/opml.xml"
```

## 성능

48,862 메시지 전체 ingest: ~30분 (자체 서버 기준). 상세는 [../ingest/performance.md](../ingest/performance.md) 참고.
