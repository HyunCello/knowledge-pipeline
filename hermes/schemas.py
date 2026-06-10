"""OpenAI function-calling 포맷 툴 스키마"""


def get_tool_schemas() -> list[dict]:
    """kg_search, kg_insert, kg_factcheck 툴 스키마"""
    return [
        {
            "type": "function",
            "function": {
                "name": "kg_search",
                "description": "지식 그래프에서 엔티티/관계 검색. warm ~0.9초. 질문의 핵심 엔티티를 추출해서 검색.",
                "parameters": {
                    "type": "object",
                    "properties": {
                        "query": {
                            "type": "string",
                            "description": "검색 쿼리 — 핵심 엔티티 이름이나 관계 키워드"
                        },
                        "top_k": {
                            "type": "integer",
                            "description": "최대 결과 수 (기본 10)",
                            "default": 10
                        }
                    },
                    "required": ["query"]
                }
            }
        },
        {
            "type": "function",
            "function": {
                "name": "kg_insert",
                "description": "지식 그래프에 새 엔티티나 관계 삽입. 대화에서 발견한 새 지식을 영속화할 때 사용.",
                "parameters": {
                    "type": "object",
                    "properties": {
                        "entity_name": {
                            "type": "string",
                            "description": "엔티티 이름 (예: 'ALICE DAIM', 'SW2-116')"
                        },
                        "entity_type": {
                            "type": "string",
                            "description": "엔티티 타입 (person|artifact|concept|organization|team|project|unknown)",
                            "default": "unknown"
                        },
                        "description": {
                            "type": "string",
                            "description": "엔티티 설명"
                        },
                        "relation_source": {
                            "type": "string",
                            "description": "관계의 출발 엔티티 (관계 삽입 시에만)"
                        },
                        "relation_target": {
                            "type": "string",
                            "description": "관계의 도착 엔티티 (관계 삽입 시에만)"
                        },
                        "relation_type": {
                            "type": "string",
                            "description": "관계 유형 (관계 삽입 시에만, 예: 'assigned_to', 'depends_on')"
                        },
                        "relation_description": {
                            "type": "string",
                            "description": "관계 설명 (관계 삽입 시에만)"
                        }
                    },
                    "required": ["entity_name"]
                }
            }
        },
        {
            "type": "function",
            "function": {
                "name": "kg_factcheck",
                "description": "지식 그래프 노드의 출처(origin)과 신뢰도(confidence) 조회. 정보의 근거를 확인할 때 사용.",
                "parameters": {
                    "type": "object",
                    "properties": {
                        "entity_name": {
                            "type": "string",
                            "description": "확인할 엔티티 이름"
                        }
                    },
                    "required": ["entity_name"]
                }
            }
        },
    ]


def get_config_schema() -> list[dict]:
    """설정 마법사 필드"""
    return [
        {
            "name": "workspace_path",
            "type": "string",
            "description": "LightRAG workspace 경로 (기본: ~/.hermes/knowledge-pipeline/workspace)",
            "default": "",
            "secret": False,
        },
        {
            "name": "auto_prefetch",
            "type": "boolean",
            "description": "매 턴마다 자동으로 KG prefetch 실행",
            "default": True,
            "secret": False,
        },
        {
            "name": "auto_sync",
            "type": "boolean",
            "description": "턴 종료 후 자동으로 KG에 새 지식 삽입",
            "default": True,
            "secret": False,
        },
    ]
