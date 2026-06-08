#!/Users/yuhyun/.hermes/hermes-agent/venv/bin/python
"""
wikidocs 책을 장(chapter) 단위로 split
Large document → ainsert() 시 SIGTERM 방지용

사용법:
  python scripts/split_books.py

입력: /tmp/wikidocs_full_book.txt, /tmp/wikidocs2_full_book.txt
출력: /tmp/wikidocs_split/book1_XX-XX.txt, book2_XX-XX.txt
"""
import re, os

def split_book(filepath, out_dir, prefix):
    os.makedirs(out_dir, exist_ok=True)
    with open(filepath, 'r', encoding='utf-8') as f:
        content = f.read()

    # 구분자 패턴: ====...==== [XX-XX] ====...====
    pattern = r'\n={10,}\n\[(\d{2}(?:-\d{1,2})?)\]\n={10,}'
    
    splits = list(re.finditer(pattern, content))
    print(f"[{prefix}] Found {len(splits)} sections")
    
    # 첫 구분자 이전 내용 (책 제목/목차)
    if splits:
        header = content[:splits[0].start()].strip()
        if header.strip():
            out_path = os.path.join(out_dir, f"{prefix}_000_header.txt")
            with open(out_path, 'w') as f:
                f.write(header)
            print(f"  -> {prefix}_000_header.txt ({len(header)} chars)")
    
    for i, match in enumerate(splits):
        section_id = match.group(1)
        start = match.start()
        end = splits[i+1].start() if i + 1 < len(splits) else len(content)
        
        section_text = content[start:end].strip()
        out_path = os.path.join(out_dir, f"{prefix}_{section_id}.txt")
        with open(out_path, 'w') as f:
            f.write(section_text)
        print(f"  -> {prefix}_{section_id}.txt ({len(section_text)} chars)")

if __name__ == "__main__":
    split_book("/tmp/wikidocs_full_book.txt", "/tmp/wikidocs_split", "book1")
    split_book("/tmp/wikidocs2_full_book.txt", "/tmp/wikidocs_split", "book2")
