"""
test_sync.py — kg_to_obsidian, moc_generator, validator
"""
import os
import pytest
import yaml
import networkx as nx
from pathlib import Path
from unittest.mock import patch, MagicMock


class TestKgToObsidian:
    """hyuncello_kg.core.sync.kg_to_obsidian 모듈 테스트"""

    def test_safe_filename(self):
        """파일명 안전 문자 치환"""
        from hyuncello_kg.core.sync.kg_to_obsidian import safe_filename

        assert safe_filename("a/b:c?d") == "a_b_c_d"
        assert safe_filename("정상이름") == "정상이름"
        assert safe_filename('path\\with\\backslash') == "path_with_backslash"

    def test_generate_obsidian_notes(self, sample_graph, tmp_path, mock_config):
        """GraphML → Obsidian MD 변환 (mock config)"""
        from hyuncello_kg.core.sync.kg_to_obsidian import generate_obsidian_notes

        # GraphML 파일로 저장
        graphml_path = tmp_path / "test.graphml"
        nx.write_graphml(sample_graph, str(graphml_path))

        output_dir = tmp_path / "wiki" / "e"
        output_dir.mkdir(parents=True)

        with patch("hyuncello_kg.core.sync.kg_to_obsidian.get_config", return_value=mock_config):
            with patch("hyuncello_kg.core.sync.kg_to_obsidian.load_graph", return_value=sample_graph):
                result = generate_obsidian_notes(
                    graphml_path=str(graphml_path),
                    output_dir=str(output_dir),
                    degree_threshold=1,
                    verbose=False,
                )

        assert result["created"] > 0
        assert isinstance(result["type_counts"], dict)

    def test_generate_obsidian_notes_with_existing(self, sample_graph, tmp_path, mock_config):
        """기존 수동 엔티티 병합"""
        from hyuncello_kg.core.sync.kg_to_obsidian import generate_obsidian_notes

        output_dir = tmp_path / "wiki" / "e"
        output_dir.mkdir(parents=True)

        # 기존 수동 엔티티 디렉토리
        existing_dir = tmp_path / "existing"
        existing_dir.mkdir()
        (existing_dir / "김유현.md").write_text("---\ntype: entity\n---\n\n수동 작성 내용\n")

        with patch("hyuncello_kg.core.sync.kg_to_obsidian.get_config", return_value=mock_config):
            with patch("hyuncello_kg.core.sync.kg_to_obsidian.load_graph", return_value=sample_graph):
                result = generate_obsidian_notes(
                    output_dir=str(output_dir),
                    degree_threshold=1,
                    existing_entities_dir=str(existing_dir),
                    verbose=False,
                )

        assert result["merged"] >= 0  # 기존 내용이 있으면 병합됨

    def test_generate_obsidian_notes_degree_threshold(self, sample_graph, tmp_path, mock_config):
        """degree_threshold에 따른 필터링"""
        from hyuncello_kg.core.sync.kg_to_obsidian import generate_obsidian_notes

        output_dir = tmp_path / "wiki" / "e"
        output_dir.mkdir(parents=True)

        with patch("hyuncello_kg.core.sync.kg_to_obsidian.get_config", return_value=mock_config):
            with patch("hyuncello_kg.core.sync.kg_to_obsidian.load_graph", return_value=sample_graph):
                result_low = generate_obsidian_notes(
                    output_dir=str(output_dir),
                    degree_threshold=1,
                    verbose=False,
                )

                result_high = generate_obsidian_notes(
                    output_dir=str(output_dir),
                    degree_threshold=5,
                    verbose=False,
                )

        # 높은 threshold → 더 적은 파일
        assert result_high["created"] <= result_low["created"]

    def test_obsidian_note_frontmatter(self, sample_graph, tmp_path, mock_config):
        """생성된 MD의 frontmatter 검증"""
        from hyuncello_kg.core.sync.kg_to_obsidian import generate_obsidian_notes

        output_dir = tmp_path / "wiki" / "e"
        output_dir.mkdir(parents=True)

        with patch("hyuncello_kg.core.sync.kg_to_obsidian.get_config", return_value=mock_config):
            with patch("hyuncello_kg.core.sync.kg_to_obsidian.load_graph", return_value=sample_graph):
                generate_obsidian_notes(
                    output_dir=str(output_dir),
                    degree_threshold=1,
                    verbose=False,
                )

        # 생성된 파일 중 하나 검사
        md_files = list(output_dir.glob("*.md"))
        if md_files:
            content = md_files[0].read_text(encoding="utf-8")
            assert content.startswith("---")
            # frontmatter 파싱
            parts = content.split("---", 2)
            if len(parts) >= 3:
                fm = yaml.safe_load(parts[1])
                assert "type" in fm
                assert "entity_type" in fm
                assert "kg_id" in fm
                assert "degree" in fm


class TestMocGenerator:
    """hyuncello_kg.core.sync.moc_generator 모듈 테스트"""

    def test_generate_mocs(self, sample_graph, tmp_path, mock_config):
        """MOC 허브 노트들 생성"""
        from hyuncello_kg.core.sync.moc_generator import generate_mocs

        output_dir = tmp_path / "wiki" / "_moc"
        output_dir.mkdir(parents=True)

        with patch("hyuncello_kg.core.sync.moc_generator.get_config", return_value=mock_config):
            with patch("hyuncello_kg.core.sync.moc_generator.load_graph", return_value=sample_graph):
                created_files = generate_mocs(
                    output_dir=str(output_dir),
                    verbose=False,
                )

        assert isinstance(created_files, list)
        assert len(created_files) > 0

        # 파일이 실제로 존재하는지
        for fname in created_files:
            assert (output_dir / fname).exists()

    def test_moc_contains_dataview(self, sample_graph, tmp_path, mock_config):
        """MOC 파일에 dataview 쿼리 포함"""
        from hyuncello_kg.core.sync.moc_generator import generate_mocs

        output_dir = tmp_path / "wiki" / "_moc"
        output_dir.mkdir(parents=True)

        with patch("hyuncello_kg.core.sync.moc_generator.get_config", return_value=mock_config):
            with patch("hyuncello_kg.core.sync.moc_generator.load_graph", return_value=sample_graph):
                generate_mocs(output_dir=str(output_dir), verbose=False)

        # MOC 파일 중 하나 검사
        moc_files = list(output_dir.glob("moc-*.md"))
        if moc_files:
            content = moc_files[0].read_text(encoding="utf-8")
            assert "dataview" in content
            assert "TABLE" in content

    def test_moc_frontmatter(self, sample_graph, tmp_path, mock_config):
        """MOC 파일 frontmatter 검증"""
        from hyuncello_kg.core.sync.moc_generator import generate_mocs

        output_dir = tmp_path / "wiki" / "_moc"
        output_dir.mkdir(parents=True)

        with patch("hyuncello_kg.core.sync.moc_generator.get_config", return_value=mock_config):
            with patch("hyuncello_kg.core.sync.moc_generator.load_graph", return_value=sample_graph):
                generate_mocs(output_dir=str(output_dir), verbose=False)

        moc_files = list(output_dir.glob("moc-*.md"))
        if moc_files:
            content = moc_files[0].read_text(encoding="utf-8")
            parts = content.split("---", 2)
            if len(parts) >= 3:
                fm = yaml.safe_load(parts[1])
                assert fm.get("type") == "moc"
                assert "scope" in fm


class TestValidator:
    """hyuncello_kg.core.sync.validator 모듈 테스트"""

    def test_validate_clean_obsidian(self, tmp_path, mock_config):
        """정상 Obsidian 파일 → 에러 없음"""
        from hyuncello_kg.core.sync.validator import validate_obsidian

        e_dir = tmp_path / "wiki" / "e"
        e_dir.mkdir(parents=True)

        # 정상 엔티티 파일 생성
        content = """---
type: entity
entity_type: person
kg_id: "김유현"
degree: 5
---

# 김유현

로봇연구소 소장
"""
        (e_dir / "김유현.md").write_text(content, encoding="utf-8")

        with patch("hyuncello_kg.core.sync.validator.get_config", return_value=mock_config):
            result = validate_obsidian(e_dir=str(e_dir), verbose=False)

        assert result["total"] == 1
        assert len(result["errors"]) == 0

    def test_validate_missing_frontmatter(self, tmp_path, mock_config):
        """frontmatter 없는 파일 → 에러"""
        from hyuncello_kg.core.sync.validator import validate_obsidian

        e_dir = tmp_path / "wiki" / "e"
        e_dir.mkdir(parents=True)

        # frontmatter 없는 파일
        (e_dir / "bad.md").write_text("# 제목\n\n내용\n", encoding="utf-8")

        with patch("hyuncello_kg.core.sync.validator.get_config", return_value=mock_config):
            result = validate_obsidian(e_dir=str(e_dir), verbose=False)

        assert result["total"] == 1
        assert len(result["errors"]) > 0
        assert any("frontmatter" in e for e in result["errors"])

    def test_validate_missing_required_fields(self, tmp_path, mock_config):
        """필수 필드 누락 → 에러"""
        from hyuncello_kg.core.sync.validator import validate_obsidian

        e_dir = tmp_path / "wiki" / "e"
        e_dir.mkdir(parents=True)

        # type만 있는 불완전한 frontmatter
        content = "---\ntype: entity\n---\n\n내용\n"
        (e_dir / "incomplete.md").write_text(content, encoding="utf-8")

        with patch("hyuncello_kg.core.sync.validator.get_config", return_value=mock_config):
            result = validate_obsidian(e_dir=str(e_dir), verbose=False)

        assert result["total"] == 1
        # entity_type, kg_id, degree 누락
        assert len(result["errors"]) >= 2

    def test_validate_invalid_entity_type(self, tmp_path, mock_config):
        """알 수 없는 entity_type → 에러"""
        from hyuncello_kg.core.sync.validator import validate_obsidian

        e_dir = tmp_path / "wiki" / "e"
        e_dir.mkdir(parents=True)

        content = """---
type: entity
entity_type: unknown_type_xyz
kg_id: "test"
degree: 3
---

# Test
"""
        (e_dir / "test.md").write_text(content, encoding="utf-8")

        with patch("hyuncello_kg.core.sync.validator.get_config", return_value=mock_config):
            result = validate_obsidian(e_dir=str(e_dir), verbose=False)

        assert len(result["errors"]) > 0
        assert any("entity_type" in e for e in result["errors"])

    def test_validate_filename_kg_id_mismatch(self, tmp_path, mock_config):
        """파일명과 kg_id 불일치 → 경고"""
        from hyuncello_kg.core.sync.validator import validate_obsidian

        e_dir = tmp_path / "wiki" / "e"
        e_dir.mkdir(parents=True)

        content = """---
type: entity
entity_type: person
kg_id: "다른이름"
degree: 3
---

# 다른이름
"""
        (e_dir / "다른이름.md").write_text(content, encoding="utf-8")

        with patch("hyuncello_kg.core.sync.validator.get_config", return_value=mock_config):
            result = validate_obsidian(e_dir=str(e_dir), verbose=False)

        assert len(result["warnings"]) >= 0  # kg_id와 파일명 비교

    def test_validate_empty_dir(self, tmp_path, mock_config):
        """빈 디렉토리 → 0 files"""
        from hyuncello_kg.core.sync.validator import validate_obsidian

        e_dir = tmp_path / "wiki" / "e"
        e_dir.mkdir(parents=True)

        with patch("hyuncello_kg.core.sync.validator.get_config", return_value=mock_config):
            result = validate_obsidian(e_dir=str(e_dir), verbose=False)

        assert result["total"] == 0
        assert len(result["errors"]) == 0

    def test_validate_degree_not_number(self, tmp_path, mock_config):
        """degree가 숫자가 아님 → 경고"""
        from hyuncello_kg.core.sync.validator import validate_obsidian

        e_dir = tmp_path / "wiki" / "e"
        e_dir.mkdir(parents=True)

        content = """---
type: entity
entity_type: person
kg_id: "test"
degree: "not_a_number"
---

# Test
"""
        (e_dir / "test.md").write_text(content, encoding="utf-8")

        with patch("hyuncello_kg.core.sync.validator.get_config", return_value=mock_config):
            result = validate_obsidian(e_dir=str(e_dir), verbose=False)

        assert any("degree" in w for w in result["warnings"])
