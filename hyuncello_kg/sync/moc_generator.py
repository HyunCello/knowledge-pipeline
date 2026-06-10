"""
MOC 허브 노트 자동 생성
Dataview 쿼리 내장
"""
import os
import yaml
import networkx as nx
from pathlib import Path
from collections import defaultdict
from ..common.config import get_config
from ..refine.loader import load_graph


VALID_TYPES = {"person", "organization", "concept", "artifact", "method", "content", "event", "data", "location", "other"}


def generate_mocs(
    graphml_path: str | None = None,
    output_dir: str | None = None,
    verbose: bool = True,
) -> list[str]:
    """
    MOC 허브 노트들 생성

    Returns: 생성된 파일 경로 리스트
    """
    config = get_config()
    G = load_graph(graphml_path)

    if output_dir is None:
        vault = config.paths.resolved("vault")
        output_dir = vault / config.paths.obsidian_moc
    else:
        output_dir = Path(output_dir).expanduser()
    os.makedirs(output_dir, exist_ok=True)

    # degree >= threshold 노드 타입별 분류
    threshold = config.obsidian.degree_threshold
    type_nodes = defaultdict(list)
    for n, d in G.nodes(data=True):
        if G.degree(n) >= threshold:
            name = d.get("entity_id", str(n))
            etype = d.get("entity_type", "other")
            deg = G.degree(n)
            type_nodes[etype].append((name, deg))

    created_files = []

    # ── MOC 템플릿 ──
    def write_moc(filename: str, title: str, scope: str, entity_type: str, items: list, extra_content: str = ""):
        fpath = output_dir / filename
        fm = {
            "type": "moc",
            "scope": scope,
            "created": "2026-06-08",
            "tags": ["moc", scope],
        }
        content = f"""---
{yaml.dump(fm, allow_unicode=True, default_flow_style=False).strip()}
---

# MOC — {title}

```dataview
TABLE degree, kg_id
FROM "wiki/e"
WHERE entity_type = "{entity_type}"
SORT degree DESC
```

## 전체 ({len(items)}개)

"""
        for name, deg in items:
            content += f"- [[{name}]] (deg={deg})\n"

        if extra_content:
            content += f"\n{extra_content}\n"

        with open(fpath, "w", encoding="utf-8") as f:
            f.write(content)
        created_files.append(filename)

    # ── 사람 ──
    people = sorted(type_nodes.get("person", []), key=lambda x: -x[1])
    write_moc("moc-people.md", "인물", "people", "person", people)

    # ── 조직 ──
    orgs = sorted(type_nodes.get("organization", []), key=lambda x: -x[1])
    write_moc("moc-teams.md", "조직/팀", "organizations", "organization", orgs)

    # ── 개념 ──
    concepts = sorted(type_nodes.get("concept", []), key=lambda x: -x[1])
    write_moc("moc-concepts.md", "개념", "concepts", "concept", concepts)

    # ── 프로젝트/산출물 ──
    artifacts = sorted(type_nodes.get("artifact", []) + type_nodes.get("event", []), key=lambda x: -x[1])
    write_moc("moc-projects.md", "프로젝트/산출물", "projects", "artifact", artifacts)

    # ── SW2 ──
    sw2_related = set()
    for n, d in G.nodes(data=True):
        if G.degree(n) >= threshold:
            name = d.get("entity_id", str(n))
            for neighbor in G.neighbors(n):
                if G.nodes[neighbor].get("entity_id", "") == "SW2":
                    sw2_related.add((name, G.degree(n), d.get("entity_type", "?")))
    sw2_related.add(("SW2", max(1, G.degree(n) if (n := next((x for x, d in G.nodes(data=True) if d.get("entity_id") == "SW2"), None)) else 1), "organization"))
    sw2_list = sorted(sw2_related, key=lambda x: -x[1])
    write_moc("moc-sw2.md", "SW2", "sw2", "organization", [(n, d) for n, d, _ in sw2_list])

    if verbose:
        print(f"MOC 생성 완료: {len(created_files)}개")
        for f in created_files:
            print(f"  {f}")

    return created_files
