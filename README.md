# Hyuncello KG MemoryProvider Plugin

## 설정

```bash
# 플러그인 활성화
hermes config set memory.provider hyuncello_kg
```

## 툴 3개

| 툴 | 설명 |
|-----|------|
| `kg_search` | KG 삼중 쿼리 — 빠른 검색 (fast mode 0.6초) |
| `kg_insert` | 새 엔티티/관계를 KG에 삽입 |
| `kg_factcheck` | 노드/엣지 origin 및 confidence 조회 |

## 의존성

- `hyuncello-kg` 패키지 (pip)
- `~/.hermes/knowledge-pipeline/workspace/` 에 GraphML 데이터
