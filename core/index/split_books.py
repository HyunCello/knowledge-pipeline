"""
wikidocs 책을 장(chapter) 단위로 split
Large document → ainsert() 시 SIGTERM 방지용

사용법:
  python -m hyuncello_kg.index.split_books
  또는 run_split_books() 함수 호출

입력: 책 파일 경로 (매개변수화)
출력: {out_dir}/{prefix}_{section_id}.txt
"""
import re
import os
from pathlib import Path


def split_book(filepath: str, out_dir: str, prefix: str) -> list[str]:
    """
    책 파일을 장(chapter) 단위로 분할

    Args:
        filepath: 원본 책 파일 경로
        out_dir: 출력 디렉토리
        prefix: 출력 파일명 접두사 (예: "book1")

    Returns:
        생성된 파일 경로 리스트
    """
    os.makedirs(out_dir, exist_ok=True)
    with open(filepath, "r", encoding="utf-8") as f:
        content = f.read()

    # 구분자 패턴: ====...==== [XX-XX] ====...====
    pattern = r"\n={10,}\n\[(\d{2}(?:-\d{1,2})?)\]\n={10,}"

    splits = list(re.finditer(pattern, content))
    print(f"[{prefix}] Found {len(splits)} sections")

    output_files = []

    # 첫 구분자 이전 내용 (책 제목/목차)
    if splits:
        header = content[: splits[0].start()].strip()
        if header.strip():
            out_path = os.path.join(out_dir, f"{prefix}_000_header.txt")
            with open(out_path, "w") as f:
                f.write(header)
            print(f"  -> {prefix}_000_header.txt ({len(header)} chars)")
            output_files.append(out_path)

    for i, match in enumerate(splits):
        section_id = match.group(1)
        start = match.start()
        end = splits[i + 1].start() if i + 1 < len(splits) else len(content)

        section_text = content[start:end].strip()
        out_path = os.path.join(out_dir, f"{prefix}_{section_id}.txt")
        with open(out_path, "w") as f:
            f.write(section_text)
        print(f"  -> {prefix}_{section_id}.txt ({len(section_text)} chars)")
        output_files.append(out_path)

    return output_files


def run_split_books(
    book_files: list[tuple[str, str]] | None = None,
    out_dir: str | None = None,
) -> list[str]:
    """
    책 분할 실행

    Args:
        book_files: [(filepath, prefix), ...] 리스트 (None이면 기본값)
        out_dir: 출력 디렉토리 (None이면 /tmp/wikidocs_split)

    Returns:
        생성된 전체 파일 경로 리스트
    """
    if book_files is None:
        book_files = [
            ("/tmp/wikidocs_full_book.txt", "book1"),
            ("/tmp/wikidocs2_full_book.txt", "book2"),
        ]
    if out_dir is None:
        out_dir = "/tmp/wikidocs_split"

    all_files = []
    for filepath, prefix in book_files:
        if not os.path.exists(filepath):
            print(f"⚠️ 파일 없음: {filepath}")
            continue
        files = split_book(filepath, out_dir, prefix)
        all_files.extend(files)

    print(f"\n총 {len(all_files)}개 장 파일 생성: {out_dir}")
    return all_files


if __name__ == "__main__":
    run_split_books()
