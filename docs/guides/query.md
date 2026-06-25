# 쿼리 가이드

## 검색 (4-way RRF)

```bash
# 전체 검색 (graph + vector + keyword + community)
hyuncello-kg query "로봇 비전 파이프라인"

# 모드 지정
hyuncello-kg query "천영훈" --mode graph
hyuncello-kg query "SLAM 알고리즘" --mode vector
hyuncello-kg query "회의록" --mode keyword
hyuncello-kg query "팀 구성" --mode community

# 2-hop 확장
hyuncello-kg query "alice_vision" --depth 2

# LLM 재랭킹
hyuncello-kg query "히어로즈컵 준비" --rerank

# 토큰 예산
hyuncello-kg query "전체 프로젝트 현황" --max-tokens 8192
```

## 그래프 순회

```bash
# 1-hop
hyuncello-kg hop "김유현"

# 2-hop
hyuncello-kg hop "alice_vision" --depth 2

# JSON 출력
hyuncello-kg hop "천영훈" --json
```

## 노드 조회

```bash
# 이름 또는 UUID
hyuncello-kg get-node "김유현"
hyuncello-kg get-node "34748ee1-..."

# JSON
hyuncello-kg get-node "alice_vision" --json
```

## 통계

```bash
hyuncello-kg stats
hyuncello-kg stats --json
```

## 커뮤니티

```bash
# 감지
hyuncello-kg community detect

# 목록
hyuncello-kg community list

# 상세
hyuncello-kg community show 3

# 리포트 생성
hyuncello-kg community report
```
