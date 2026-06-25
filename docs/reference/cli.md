# CLI 레퍼런스

## ingest

외부 소스 적재.

```
hyuncello-kg ingest --source=<source> [flags]
```

| 플래그 | 설명 | 기본값 |
|--------|------|--------|
| `--source` | 데이터 소스: linear\|notion\|slack\|kakao\|rss | linear |
| `--from-raw` | Raw 데이터에서 추출 (timestamp 또는 'latest') | — |
| `--fetch-only` | Raw 데이터 fetch만, 추출 안 함 | false |
| `--incremental` | Watermark 이후 새 데이터만 | false |
| `--limit` | 항목 수 제한 (0=전체) | 0 |
| `--dry-run` | DB 쓰기 없이 추출만 | false |
| `--channel` | Slack 채널 ID (콤마 구분) | — |
| `--db` | DuckDB 경로 오버라이드 | — |

## query

4-way RRF 검색.

```
hyuncello-kg query [text] [flags]
```

| 플래그 | 설명 | 기본값 |
|--------|------|--------|
| `--mode` | all\|graph\|vector\|keyword\|community | all |
| `--depth` | 그래프 순회 깊이 (1\|2) | 1 |
| `--top-k` | 결과 수 | 10 |
| `--rerank` | LLM 재랭킹 | false |
| `--max-tokens` | 토큰 예산 (0=32768, -1=비활성) | 0 |
| `--gleaning` | 반복 추출 (0~3) | 0 |
| `--json` | JSON 출력 | false |

## hop

그래프 순회.

```
hyuncello-kg hop [node-id 또는 name] [flags]
```

| 플래그 | 설명 | 기본값 |
|--------|------|--------|
| `--depth` | 순회 깊이 (1\|2) | 1 |
| `--top-k` | 결과 수 | 10 |
| `--json` | JSON 출력 | false |

## get-node

노드 조회.

```
hyuncello-kg get-node [id 또는 name] [flags]
```

| 플래그 | 설명 | 기본값 |
|--------|------|--------|
| `--json` | JSON 출력 | false |

## insert

수동 노드/엣지 삽입.

```
hyuncello-kg insert [name] [flags]
```

| 플래그 | 설명 | 기본값 |
|--------|------|--------|
| `--type` | 엔티티 타입 | concept |
| `--source` | 소스 | manual |
| `--rel-source` | 엣지 source 노드 | — |
| `--rel-target` | 엣지 target 노드 | — |
| `--rel-type` | 엣지 관계 타입 | — |

## extract

LLM 엔티티 추출 (KG 쓰기 없이).

```
hyuncello-kg extract [text] [flags]
```

| 플래그 | 설명 | 기본값 |
|--------|------|--------|
| `--gleaning` | 반복 추출 (0~3) | 0 |
| `--json` | JSON 출력 | false |

## alembic

LLM 추출 → KG upsert.

```
hyuncello-kg alembic [text]
```

## community

커뮤니티 감지/조회/리포트.

```
hyuncello-kg community <subcommand>
```

| 서브명령 | 설명 |
|-----------|------|
| `detect` | Louvain 알고리즘 실행 |
| `list` | 커뮤니티 목록 |
| `show <id>` | 커뮤니티 상세 |
| `report` | LLM 리포트 생성 |

## review

Entity Resolution 결정 리뷰.

```
hyuncello-kg review <subcommand>
```

| 서브명령 | 설명 |
|-----------|------|
| `list` | pending 결정 목록 |
| `confirm <id>` | 결정 확정 |
| `reject <id>` | 결정 거부 |
| `stats` | 통계 |

## migrate

DuckDB → Neo4j 마이그레이션.

```
hyuncello-kg migrate [flags]
```

| 플래그 | 설명 | 기본값 |
|--------|------|--------|
| `--batch-size` | 배치 크기 | 1000 |
| `--dry-run` | dry-run | false |

## mcp

MCP 서버.

```
hyuncello-kg mcp [flags]
```

| 플래그 | 설명 | 기본값 |
|--------|------|--------|
| `--transport` | stdio\|http | stdio |
| `--addr` | HTTP 주소 | :9100 |

## stats

KG 통계.

```
hyuncello-kg stats [flags]
```

| 플래그 | 설명 | 기본값 |
|--------|------|--------|
| `--json` | JSON 출력 | false |

## version

버전 정보.

```
hyuncello-kg version
```
