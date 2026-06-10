"""
MeCab 기반 키워드 추출기 — KG²RAG fast query 모드용

싱글턴 MeCab 인스턴스 + 도메인 사용자사전 + 불용어 필터
콜드스타트: 0초 (MeCab은 사전 로드만, Kiwi 대비 1000x 빠름)
"""
import yaml
from pathlib import Path

from ..common.config import PROJECT_ROOT

# ── 추출 대상 형태소 태그 ──
_TARGET_TAGS = frozenset({
    "NNG",   # 일반 명사
    "NNP",   # 고유 명사
    "SL",    # 외국어 (영문)
    "SN",    # 숫자
})

# ── 한국어 불용어 세트 (조사/어미/보조용언/대명사 등) ──
_STOPWORDS: frozenset[str] = frozenset({
    # 조사
    "은", "는", "이", "가", "을", "를", "에", "의", "와", "과", "도", "만",
    "까지", "부터", "처럼", "밖에", "대로", "만큼", "마다", "뿐", "요",
    # 어미
    "하다", "되다", "있다", "없다", "이다", "아니다", "하다", "되다",
    "했다", "한다", "된다", "됐다", "할", "될",
    # 보조용언
    "보다", "주다", "받다", "가다", "오다", "싶다", "지다", "말다", "버리다", "치다",
    # 대명사/지시어
    "이", "그", "저", "것", "수", "때", "일", "년", "월", "일",
    # 일반 불용어
    "등", "및", "또", "더", "매우", "정말", "아주", "가장", "모든", "어떤",
    "이런", "그런", "저런", "다른", "새로", "다시", "이미", "아직", "잘",
    "어떻다", "이렇다", "그렇다", "저렇다",
})


def _load_user_words(keywords_path: Path | None = None) -> list[dict]:
    """config/keywords.yaml → 사용자 키워드 목록 로드

    Returns: [{"word": str, "tag": str, "score": int}, ...]
    """
    if keywords_path is None:
        keywords_path = PROJECT_ROOT / "config" / "keywords.yaml"

    if not keywords_path.exists():
        return []

    with open(keywords_path) as f:
        data = yaml.safe_load(f) or {}

    user_words = data.get("user_words", [])
    result: list[dict] = []
    for entry in user_words:
        word = entry.get("word", "")
        if not word:
            continue
        tag = entry.get("tag", "NNP")
        score = entry.get("score", 10)
        result.append({"word": word, "tag": tag, "score": score})

    return result


# ── MeCab 싱글턴 ──
_mecab = None
_mecab_user_words_loaded = False


def _get_mecab():
    """MeCab 싱글턴 인스턴스 반환 (콜드스타트 0초)"""
    global _mecab
    if _mecab is not None:
        return _mecab

    try:
        import mecab
    except ImportError:
        # MeCab 없으면 Kiwi로 폴백
        raise ImportError(
            "python-mecab-ko가 설치되지 않았습니다. "
            "`pip install python-mecab-ko`로 설치하세요."
        )

    _mecab = mecab.MeCab()

    return _mecab


# ── Kiwi 폴백 ──────────────────────────────────────────────
_kiwi = None

def _get_kiwi():
    """Kiwi 싱글턴 인스턴스 반환 (MeCab 대체)"""
    global _kiwi
    if _kiwi is not None:
        return _kiwi
    from kiwipiepy import Kiwi
    _kiwi = Kiwi()
    # 사용자사전 로드
    kpath = PROJECT_ROOT / "config" / "keywords.yaml"
    if kpath.exists():
        with open(kpath) as f:
            data = yaml.safe_load(f) or {}
        for entry in data.get("user_words", []):
            try:
                _kiwi.add_user_word(entry["word"], tag=entry.get("tag", "NNP"))
            except Exception:
                pass
    return _kiwi


def extract_keywords(text: str) -> list[str]:
    """형태소 분석 → 키워드 추출 (MeCab → Kiwi 폴백)

    Args:
        text: 분석할 텍스트 (질문 문장 등)

    Returns:
        중복 제거된 키워드 리스트 (불용어 필터링됨)
    """
    use_kiwi = False
    try:
        m = _get_mecab()
        tokens = m.pos(text)
    except ImportError:
        # MeCab 없으면 Kiwi로 폴백
        k = _get_kiwi()
        kiwi_tokens = k.tokenize(text)
        tokens = [(t.form, t.tag) for t in kiwi_tokens]
        use_kiwi = True

    keywords = []
    seen: set[str] = set()

    for word, tag in tokens:
        # 태그 필터
        if tag not in _TARGET_TAGS:
            continue
        # 불용어 필터
        if word in _STOPWORDS:
            continue
        # 1음절 제외 (숫자/영문은 예외)
        if len(word) == 1 and tag not in ("SL", "SN"):
            continue
        # 중복 제거
        if word not in seen:
            seen.add(word)
            keywords.append(word)

    return keywords


# ── A. 동적 키워드 추가 ──────────────────────────────────────

def add_keyword(word: str, tag: str = "NNP", score: int = 10, persist: bool = True) -> bool:
    """키워드를 keywords.yaml에 즉시 추가 (MeCab은 add_user_word 미지원 → 영구 저장만)

    Args:
        word: 등록할 단어 (예: "히어로즈컵")
        tag: 형태소 태그 (기본 NNP=고유명사)
        score: 가중치 (MeCab에서는 미사용, 호환성 유지)
        persist: True면 keywords.yaml에도 영구 저장

    Returns:
        True=신규 등록, False=이미 존재
    """
    # MeCab은 동적 사용자사전 추가 미지원 → 영구 저장만 수행
    if not persist:
        return False

    keywords_path = PROJECT_ROOT / "config" / "keywords.yaml"
    if keywords_path.exists():
        with open(keywords_path) as f:
            data = yaml.safe_load(f) or {}
    else:
        data = {}

    user_words = data.get("user_words", [])
    # YAML 중복 체크
    for entry in user_words:
        if entry.get("word") == word:
            return False

    user_words.append({"word": word, "tag": tag, "score": score})
    data["user_words"] = user_words

    with open(keywords_path, "w", encoding="utf-8") as f:
        yaml.dump(data, f, default_flow_style=False, allow_unicode=True, sort_keys=False)

    return True


# ── B. 인덱싱 후 신규 엔티티 → 키워드 자동 등록 ───────────────────

def register_new_entities(
    working_dir: str,
    prev_node_count: int = 0,
    min_length: int = 2,
    tag: str = "NNP",
    score: int = 10,
) -> list[str]:
    """GraphML에서 신규 노드 추출 → MeCab이 인식 못하는 엔티티명 자동 등록

    인덱싱 전 노드 수를 받아서, 인덱싱 후 증분 노드만 스캔.
    MeCab이 해당 엔티티명을 1개 토큰으로 인식 못하면 add_keyword().

    Args:
        working_dir: LightRAG 워크스페이스 경로
        prev_node_count: 인덱싱 전 노드 수 (0이면 전체 스캔)
        min_length: 최소 엔티티명 길이
        tag: 등록할 형태소 태그
        score: 등록할 가중치

    Returns:
        등록된 엔티티명 리스트
    """
    import networkx as nx
    import os

    graph_path = os.path.join(working_dir, "graph_chunk_entity_relation.graphml")
    if not os.path.exists(graph_path):
        return []

    G = nx.read_graphml(graph_path)

    # prev_node_count 이후의 노드만 스캔 (증분)
    nodes = list(G.nodes(data=True))
    if prev_node_count > 0:
        nodes = nodes[prev_node_count:]

    registered = []
    for _node_id, data in nodes:
        entity_name = data.get("entity_id", "")
        if not entity_name or len(entity_name) < min_length:
            continue

        # MeCab이 이미 인식하는지 체크
        keywords = extract_keywords(entity_name)
        if entity_name not in keywords:
            if add_keyword(entity_name, tag=tag, score=score):
                registered.append(entity_name)

    return registered
