"""
Frontmatter 일관성 검증
wiki/e/ 내 .md 파일의 YAML frontmatter 검사
"""
import os
import re
import yaml
from pathlib import Path
from collections import Counter
from ..common.config import get_config


VALID_TYPES = {"person", "organization", "concept", "artifact", "method", "content", "event", "data", "location", "other"}


def validate_obsidian(
    e_dir: str | None = None,
    verbose: bool = True,
) -> dict:
    """
    wiki/e/ frontmatter 검증

    Returns:
        {
            "total": int,
            "errors": list[str],
            "warnings": list[str],
            "type_counts": dict,
        }
    """
    config = get_config()

    if e_dir is None:
        vault = config.paths.resolved("vault")
        e_dir = vault / config.paths.obsidian_e
    else:
        e_dir = Path(e_dir).expanduser()

    required_fields = set(config.obsidian.frontmatter_required)

    errors = []
    warnings = []
    type_counts = Counter()

    files = sorted(e_dir.glob("*.md"))

    for fpath in files:
        try:
            content = fpath.read_text(encoding="utf-8")
        except Exception as e:
            errors.append(f"{fpath.name}: 읽기 실패 - {e}")
            continue

        # frontmatter 파싱
        if not content.startswith("---"):
            errors.append(f"{fpath.name}: frontmatter 없음")
            continue

        parts = content.split("---", 2)
        if len(parts) < 3:
            errors.append(f"{fpath.name}: frontmatter 파싱 실패")
            continue

        try:
            fm = yaml.safe_load(parts[1])
        except Exception as e:
            errors.append(f"{fpath.name}: YAML 파싱 실패 - {e}")
            continue

        if not isinstance(fm, dict):
            errors.append(f"{fpath.name}: frontmatter가 dict가 아님")
            continue

        # 필수 필드
        for field in required_fields:
            if field not in fm:
                errors.append(f"{fpath.name}: 필수 필드 '{field}' 누락")

        # entity_type 검증
        etype = fm.get("entity_type", "")
        type_counts[etype] += 1
        if etype and etype not in VALID_TYPES:
            errors.append(f"{fpath.name}: 알 수 없는 entity_type '{etype}'")

        # 파일명-kg_id 불일치
        kg_id = fm.get("kg_id", "")
        safe_kg_id = re.sub(r'[/\\:*?"<>|]', '_', kg_id)
        if safe_kg_id + ".md" != fpath.name:
            warnings.append(f"{fpath.name}: kg_id='{kg_id}'과 파일명 불일치")

        # degree 타입
        deg = fm.get("degree")
        if deg is not None and not isinstance(deg, (int, float)):
            warnings.append(f"{fpath.name}: degree가 숫자가 아님: {deg}")

    if verbose:
        print(f"=== Frontmatter 검증 ===")
        print(f"총 파일: {len(files)}")
        print(f"\nentity_type 분포:")
        for t, c in type_counts.most_common():
            marker = "❌" if t not in VALID_TYPES else "✅"
            print(f"  {marker} {t}: {c}개")
        print(f"\n오류 ({len(errors)}개):")
        for e in errors[:10]:
            print(f"  ❌ {e}")
        if len(errors) > 10:
            print(f"  ... 외 {len(errors)-10}개")
        print(f"\n경고 ({len(warnings)}개):")
        for w in warnings[:10]:
            print(f"  ⚠️ {w}")

    return {
        "total": len(files),
        "errors": errors,
        "warnings": warnings,
        "type_counts": dict(type_counts),
    }
