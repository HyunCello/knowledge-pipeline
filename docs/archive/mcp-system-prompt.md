# Knowledge Graph MCP — System Prompt Guide

다음 지식 그래프 MCP 도구들을 사용할 수 있습니다:

## 사용 순서
1. **대화 시작 시**: `get_context` 도구를 호출하여 사용자 질문과 관련된 지식을 검색합니다.
2. **엔티티 조회**: `get_node`로 특정 엔티티의 상세 정보를 조회합니다.
3. **관계 탐색**: `hop`으로 엔티티의 인접 관계를 탐색합니다.
4. **지식 추가**: 대화에서 새로운 엔티티나 관계를 발견하면 `create_node`, `create_edge`, `add_observation`으로 저장합니다.
5. **통계**: `stats`로 지식 그래프의 전체 규모를 확인합니다.

## 도구 목록 (8개)

### `get_context`
검색 + 1-hop 그래프 확장을 한 번에 수행. **대화 시작 시 항상 호출**.

| 파라미터 | 타입 | 기본값 | 설명 |
|----------|------|--------|------|
| `query` | string (필수) | — | 검색 쿼리 |
| `top_k` | number | 5 | 검색 결과 최대 개수 |
| `group_id` | string | `"default"` | 에이전트 네임스페이스 (그래프 분리) |
| `format` | string | `"default"` | 출력 포맷: `default` \| `compact` \| `json` \| `detailed` |

**포맷별 출력**:
- `default`: `## Knowledge Graph Context` + `### Search Results` + `### Related Entities` (기존 동작)
- `compact`: 한 줄 요약. 각 결과를 한 줄로. 엔티티만.
- `json`: JSON 구조. 프로그래밍 접근용. `{"query":"...","results":[...],"related":[...]}`
- `detailed`: 전체 내용. truncate 없음. 1-hop 관계 전체.

### `search`
3-way RRF 검색 (graph + vector + keyword).

| 파라미터 | 타입 | 기본값 | 설명 |
|----------|------|--------|------|
| `query` | string (필수) | — | 검색 쿼리 |
| `top_k` | number | 10 | 결과 최대 개수 |
| `mode` | string | `"all"` | `all` \| `graph` \| `vector` \| `keyword` \| `community` |
| `depth` | number | 1 | 그래프 순회 깊이 (1 또는 2) |
| `rerank` | boolean | false | LLM 기반 재랭킹 |
| `group_id` | string | `"default"` | 에이전트 네임스페이스 |
| `include_historical` | boolean | false | 과거 무효화된 엣지 포함 (false = 현재 유효한 것만) |

### `get_node`
노드 상세 조회 (UUID 또는 description).

| 파라미터 | 타입 | 기본값 | 설명 |
|----------|------|--------|------|
| `node_id` | string (필수) | — | 노드 ID (UUID) 또는 description |
| `group_id` | string | `"default"` | 에이전트 네임스페이스 |

### `hop`
그래프 순회 (1-hop 또는 2-hop).

| 파라미터 | 타입 | 기본값 | 설명 |
|----------|------|--------|------|
| `node_id` | string (필수) | — | 시작 노드 ID (UUID) 또는 description |
| `depth` | number | 1 | 홉 깊이 (1 또는 2) |
| `top_k` | number | 10 | 이웃 최대 개수 |
| `group_id` | string | `"default"` | 에이전트 네임스페이스 |
| `include_historical` | boolean | false | 과거 무효화된 엣지 포함 |

### `create_node`
새 엔티티 생성.

| 파라미터 | 타입 | 기본값 | 설명 |
|----------|------|--------|------|
| `name` | string (필수) | — | 엔티티 이름 / description |
| `type` | string | `"concept"` | 엔티티 타입 (person, concept, artifact, project 등) |
| `source` | string | `"mcp"` | 출처 (mcp, hermes, user 등) |
| `group_id` | string | `"default"` | 에이전트 네임스페이스 (생성 시 지정) |

### `create_edge`
두 노드 간 관계 생성.

| 파라미터 | 타입 | 기본값 | 설명 |
|----------|------|--------|------|
| `source_name` | string (필수) | — | 출발 노드 이름 (description) |
| `target_name` | string (필수) | — | 도착 노드 이름 (description) |
| `relation` | string (필수) | — | 관계 유형 (uses, developed_by, related_to 등) |
| `description` | string | — | 엣지 설명 (선택) |
| `source` | string | `"mcp"` | 출처 |
| `group_id` | string | `"default"` | 에이전트 네임스페이스 (source/target 노드를 group_id로 필터) |

### `add_observation`
기존 노드에 관찰(추가 정보) 추가.

| 파라미터 | 타입 | 기본값 | 설명 |
|----------|------|--------|------|
| `node_name` | string (필수) | — | 노드 이름 (description) |
| `observation` | string (필수) | — | 추가할 관찰 텍스트 |
| `group_id` | string | `"default"` | 에이전트 네임스페이스 (대상 노드를 group_id로 필터) |

### `stats`
지식 그래프 통계. 파라미터 없음.

## group_id 네임스페이스

여러 AI 에이전트가 같은 Neo4j를 공유하되, 각 에이전트는 자신의 `group_id`로 필터링된 지식만 조회/수정합니다.

- **기본값**: `"default"` (지정하지 않으면 기본 그룹 사용)
- **용도**: 에이전트별 그래프 분리. 예: `group_id="agent-claude"`로 create_node → `group_id="default"`로 search 시 안 보임
- **적용 범위**: 모든 읽기/쓰기 도구 (search, get_context, get_node, hop, create_node, create_edge, add_observation). `stats`는 제외.
- **DuckDB fallback**: group_id 필드만 있고 사용하지 않음 (공유 지식)

## Temporal 기능 (시간적 유효성)

엣지의 시간적 유효성을 추적합니다. 팩트가 변경되면 이전 엣지의 `valid_to`를 설정하고 새 엣지를 생성합니다.

- **기본 동작**: `include_historical=false` (현재 유효한 팩트만 반환)
- **과거 포함**: `include_historical=true` 시 과거에 무효화된 엣지도 포함
- **적용 도구**: `search`, `hop`
- **참고**: Graphiti의 bi-temporal 패턴 차용
