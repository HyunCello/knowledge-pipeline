"""
NetworkX GraphML → Obsidian 마크다운 변환기
LightRAG 워크스페이스의 지식 그래프를 Obsidian 노트로 변환

출력 구조:
  entities/  → 엔티티 노트 (위키링크로 상호 참조)
  concepts/  → 개념 노트
  index-kg.md → 전체 그래프 개요
"""
import os
import json
import networkx as nx
from collections import Counter

WORKING_DIR = os.path.expanduser("~/.hermes/lightrag_workspace")
VAULT = "/Users/yuhyun/Library/Mobile Documents/iCloud~md~obsidian/Documents/HyunCello/HyunCello_WIKI"
GRAPHML = os.path.join(WORKING_DIR, "graph_chunk_entity_relation.graphml")

def safe_filename(name: str) -> str:
    """Obsidian에서 안전한 파일명 생성"""
    return name.replace("/", "-").replace(":", "-").replace("#", "-").replace("|", "-").replace("?", "-").replace("*", "-").replace('"', "-").replace("<", "-").replace(">", "-")

def classify_entity(name: str, data: dict) -> str:
    """엔티티를 entity/concept으로 분류"""
    description = data.get("description", "").lower()
    name_lower = name.lower()
    
    # 개념 키워드
    concept_keywords = ["concept", "method", "framework", "model", "approach", "architecture",
                        "ontology", "rag", "kg", "llm", "pipeline", "workflow", "pattern",
                        "개념", "방법", "모델", "프레임워크", "아키텍처"]
    
    for kw in concept_keywords:
        if kw in name_lower or kw in description:
            return "concept"
    
    return "entity"

def export_graph_to_obsidian(dry_run: bool = True):
    """LightRAG GraphML → Obsidian 마크다운 파일들"""
    if not os.path.exists(GRAPHML):
        print(f"❌ GraphML 없음: {GRAPHML}")
        return

    G = nx.read_graphml(GRAPHML)
    print(f"그래프 로드: {G.number_of_nodes()} 노드, {G.number_of_edges()} 엣지")

    # 노드 타입별 분류
    entities_dir = os.path.join(VAULT, "wiki", "entities")
    concepts_dir = os.path.join(VAULT, "wiki", "concepts")
    os.makedirs(entities_dir, exist_ok=True)
    os.makedirs(concepts_dir, exist_ok=True)

    entity_count = 0
    concept_count = 0
    chunk_count = 0

    # 노드 통계
    entity_names = []
    node_types = Counter()

    for node_id, data in G.nodes(data=True):
        entity_name = data.get("entity_name", str(node_id))
        node_type = data.get("type", "unknown")
        node_types[node_type] += 1

        # chunk 노드 스킵 (문서 청크는 엔티티가 아님)
        if node_type == "chunk" or entity_name.startswith("doc-"):
            chunk_count += 1
            continue

        entity_names.append(entity_name)

        # 분류
        category = classify_entity(entity_name, data)
        output_dir = concepts_dir if category == "concept" else entities_dir

        # 이웃 찾기 → 위키링크 생성
        neighbors = list(G.neighbors(node_id))
        links = []
        for nb in neighbors:
            nb_data = G.nodes[nb] if nb in G.nodes else {}
            nb_name = nb_data.get("entity_name", str(nb))
            if not nb_name.startswith("doc-"):
                links.append(nb_name)

        # 관계 정보
        relations = []
        for src, tgt, edge_data in G.edges(node_id, data=True):
            target_name = G.nodes[tgt].get("entity_name", str(tgt)) if tgt in G.nodes else str(tgt)
            if target_name.startswith("doc-"):
                continue
            keywords = edge_data.get("keywords", "")
            desc = edge_data.get("description", "")[:100]
            relations.append({
                "target": target_name,
                "keywords": keywords,
                "description": desc
            })

        # 마크다운 생성
        description = data.get("description", "")
        safe_name = safe_filename(entity_name)
        
        # 기존 파일 확인
        existing_file = None
        for ext in [".md"]:
            path = os.path.join(output_dir, f"{safe_name}{ext}")
            if os.path.exists(path):
                existing_file = path
                break

        content = f"""---
type: {category}
source: lightrag
graph_id: {node_id}
degree: {G.degree(node_id)}
created: {data.get('created_at', 'unknown')}
---

# {entity_name}

**Type**: {category}
**Degree**: {G.degree(node_id)} (그래프 중심성)

## Description
{description}

## Related Entities
{chr(10).join(f'- [[{l}]]' for l in sorted(set(links))[:30]) if links else 'None'}

## Relationships
{chr(10).join(f'- [[{r["target"]}]] ({r["keywords"]}): {r["description"]}' for r in relations[:20]) if relations else 'None'}
"""

        if category == "concept":
            concept_count += 1
        else:
            entity_count += 1

        if dry_run:
            if entity_count + concept_count <= 5:
                print(f"\n  [{category}] {entity_name} (degree={G.degree(node_id)})")
                print(f"    파일: {os.path.join(output_dir, f'{safe_name}.md')}")
                print(f"    관계: {len(relations)}개, 링크: {len(links)}개")
        else:
            filepath = os.path.join(output_dir, f"{safe_name}.md")
            with open(filepath, "w", encoding="utf-8") as f:
                f.write(content)

    # 그래프 개요 인덱스
    print(f"\n{'='*60}")
    print(f"변환 결과")
    print(f"{'='*60}")
    print(f"총 노드: {G.number_of_nodes()}")
    print(f"  엔티티: {entity_count}")
    print(f"  개념: {concept_count}")
    print(f"  청크(스킵): {chunk_count}")
    print(f"  기타: {G.number_of_nodes() - entity_count - concept_count - chunk_count}")
    print(f"노드 타입 분포: {dict(node_types)}")
    print(f"총 엣지: {G.number_of_edges()}")

    # 상위 중심성 노드
    print(f"\n상위 15개 중심성 노드 (degree 기준):")
    degree_sorted = sorted(G.nodes(data=True), key=lambda x: G.degree(x[0]), reverse=True)
    for i, (nid, ndata) in enumerate(degree_sorted[:15]):
        name = ndata.get("entity_name", str(nid))
        deg = G.degree(nid)
        print(f"  {i+1}. {name} (degree={deg})")

    if dry_run:
        print(f"\n💡 dry_run=True — 실제 파일 생성 안 함. 실행하려면 dry_run=False")
    else:
        print(f"\n✅ 파일 생성 완료: entities/ {entity_count}개, concepts/ {concept_count}개")

if __name__ == "__main__":
    # 먼저 dry_run으로 확인
    export_graph_to_obsidian(dry_run=True)
