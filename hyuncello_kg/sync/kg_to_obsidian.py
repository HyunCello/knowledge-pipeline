"""
GraphML → Obsidian wiki/e/ 변환기
degree >= threshold 인 노드만 flat MD로 생성
기존 수동 엔티티 내용 병합
"""
import os
import re
import yaml
import networkx as nx
from pathlib import Path
from collections import defaultdict
from ..common.config import get_config
from ..refine.loader import load_graph, get_degree_map


def safe_filename(name: str) -> str:
    """파일명에 안전하지 않은 문자 치환"""
    return re.sub(r'[/\\:*?"<>|]', '_', name).strip()


def generate_obsidian_notes(
    graphml_path: str | None = None,
    output_dir: str | None = None,
    degree_threshold: int | None = None,
    existing_entities_dir: str | None = None,
    verbose: bool = True,
) -> dict:
    """
    GraphML → wiki/e/ flat MD 변환

    Args:
        graphml_path: GraphML 파일 경로 (None이면 config 사용)
        output_dir: 출력 디렉토리 (None이면 vault/wiki/e/)
        degree_threshold: 최소 degree (None이면 config 사용)
        existing_entities_dir: 기존 수동 엔티티 디렉토리
        verbose: 진행 출력

    Returns:
        {"created": int, "merged": int, "skipped": int, "type_counts": dict}
    """
    config = get_config()
    threshold = degree_threshold or config.obsidian.degree_threshold

    # 그래프 로드
    G = load_graph(graphml_path)

    # 출력 디렉토리
    if output_dir is None:
        vault = config.paths.resolved("vault")
        output_dir = vault / config.paths.obsidian_e
    else:
        output_dir = Path(output_dir).expanduser()
    os.makedirs(output_dir, exist_ok=True)

    # 기존 수동 엔티티 읽기
    existing_content = {}
    if existing_entities_dir:
        entities_path = Path(existing_entities_dir).expanduser()
        if entities_path.is_dir():
            for f in entities_path.iterdir():
                if f.suffix == ".md":
                    try:
                        existing_content[f.stem] = f.read_text(encoding="utf-8")
                    except Exception:
                        pass

    # degree >= threshold 노드만
    created = 0
    merged = 0
    type_counts = defaultdict(int)

    for n, d in G.nodes(data=True):
        deg = G.degree(n)
        if deg < threshold:
            continue

        name = d.get("entity_id", str(n))
        etype = d.get("entity_type", "other")
        desc = str(d.get("description", ""))
        type_counts[etype] += 1

        fname = safe_filename(name) + ".md"
        fpath = output_dir / fname

        # 관계 수집
        relations = defaultdict(set)
        for u, v, data in G.edges(n, data=True):
            neighbor = v if u == n else u
            target = G.nodes[neighbor].get("entity_id", str(neighbor)) if neighbor in G.nodes else str(neighbor)
            rel = data.get("relation", "related")
            relations[rel].add(target)

        # 기존 수동 내용 병합
        manual_section = ""
        existing_key = name.lower().replace(" ", "-")
        for key, content in existing_content.items():
            if key.lower() in [name.lower(), existing_key]:
                body = re.sub(r'^---\n.*?\n---\n', '', content, flags=re.DOTALL).strip()
                manual_section = f"\n## 수동 작성 내용 (기존)\n\n{body}\n"
                merged += 1
                break

        # frontmatter
        fm = {
            "type": "entity",
            "entity_type": etype,
            "kg_id": name,
            "degree": deg,
            "source": "lightrag",
            "tags": ["entity", etype],
        }

        # 관계 섹션
        rel_lines = []
        for rtype in sorted(relations.keys()):
            targets = sorted(relations[rtype])[:config.obsidian.max_links_per_relation]
            rel_lines.append(f"\n### {rtype}\n")
            for t in targets:
                rel_lines.append(f"- [[{t}]]")

        note = f"---\n{yaml.dump(fm, allow_unicode=True, default_flow_style=False).strip()}\n---\n\n# {name}\n\n{desc}\n\n## 관계{''.join(rel_lines)}{manual_section}"

        with open(fpath, "w", encoding="utf-8") as f:
            f.write(note)
        created += 1

    result = {"created": created, "merged": merged, "type_counts": dict(type_counts)}

    if verbose:
        print(f"=== Obsidian 변환 완료 ===")
        print(f"생성: {created}개 (degree >= {threshold})")
        print(f"수동 내용 병합: {merged}개")
        for t, c in sorted(type_counts.items(), key=lambda x: -x[1]):
            print(f"  {t}: {c}개")

    return result
