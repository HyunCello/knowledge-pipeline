# Knowledge Graph MCP — System Prompt Guide

다음 지식 그래프 MCP 도구들을 사용할 수 있습니다:

## 사용 순서
1. **대화 시작 시**: `get_context` 도구를 호출하여 사용자 질문과 관련된 지식을 검색합니다.
2. **엔티티 조회**: `get_node`로 특정 엔티티의 상세 정보를 조회합니다.
3. **관계 탐색**: `hop`으로 엔티티의 인접 관계를 탐색합니다.
4. **지식 추가**: 대화에서 새로운 엔티티나 관계를 발견하면 `create_node`, `create_edge`, `add_observation`으로 저장합니다.
5. **통계**: `stats`로 지식 그래프의 전체 규모를 확인합니다.

## 도구 목록
- `get_context(query, top_k=5)`: 검색 + 1-hop 그래프 확장을 한 번에 수행. 대화 시작 시 항상 호출.
- `search(query, top_k=10, mode=all, depth=1)`: 3-way RRF 검색 (graph + vector + keyword)
- `get_node(node_id)`: 노드 상세 조회
- `hop(node_id, depth=1, top_k=10)`: 그래프 순회
- `create_node(name, type=concept, source=mcp)`: 새 엔티티 생성
- `create_edge(source_name, target_name, relation, description?, source=mcp)`: 관계 생성
- `add_observation(node_name, observation)`: 기존 노드에 관찰 추가
- `stats()`: 지식 그래프 통계
