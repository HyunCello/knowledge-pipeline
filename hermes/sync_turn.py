"""Command Pipeline — Collect → Extract → Validate → Persist

sync_turn과 on_memory_write의 쓰기 로직을 분리.
MeCab(2ms, 1차) → LLM(1-2초, 2차 폴백) → 품질 게이트 → insert
"""
import json
import logging
import re
from typing import Any

logger = logging.getLogger("hermes.memory.hyuncello_kg.sync_turn")


# ── MeCab/Kiwi 싱글턴 ──

_MECAB = None
_MECAB_FALLBACK_KIWI = None
_USE_KIWI = False


def _get_mecab():
    """MeCab 싱글턴 (Kiwi 폴백)"""
    global _MECAB, _USE_KIWI
    if _USE_KIWI:
        return _get_kiwi()
    if _MECAB is not None:
        return _MECAB
    try:
        import mecab
        _MECAB = mecab.MeCab()
        return _MECAB
    except ImportError:
        logger.info("MeCab 미설치 → Kiwi 폴백 모드")
        _USE_KIWI = True
        return _get_kiwi()


def _get_kiwi():
    global _MECAB_FALLBACK_KIWI
    if _MECAB_FALLBACK_KIWI is not None:
        return _MECAB_FALLBACK_KIWI
    from kiwipiepy import Kiwi
    _MECAB_FALLBACK_KIWI = Kiwi()
    return _MECAB_FALLBACK_KIWI


def _pos_tag(text):
    """형태소 분석 (MeCab/Kiwi 자동 폴백) → (word, tag) 리스트"""
    if _USE_KIWI:
        kiwi = _get_kiwi()
        return [(t.form, t.tag) for t in kiwi.tokenize(text)]
    m = _get_mecab()
    return m.pos(text)


# ── LLM 추출 프롬프트 ──

_EXTRACT_PROMPT = """다음 대화에서 의미있는 엔티티만 추출. 규칙:
- 사람 이름, 팀/조직, 이슈 ID(SW2-XX), 기술 용어, 프로절트명만
- 조사/어미/불용어/일상어/대명사 제외 (지금, 했음, 뭐해, 이거, 저거, 그냥, 근데, 있어, 돼서, 때문, 같은, 같이, 또한, 역시, 역할, 방법, 이유, 내용, 결과, 상황, 부분, 것, 수, 때, 더, 안, 중, 등, 거, 됨, 함, 쪽, 측, 관, 건, 점, 때)
- 한국어는 3글자 이상만 (2글자 이하는 일반어/조사일 가능성 높음)
- confidence 0.7 미만은 제외 (불확실하면 넣지 마)
- 엔티티가 없으면 빈 배열
- 반드시 JSON만 출력

예시:
User: "박시형 두개인 이유 조사해볼까"
→ {{"entities": [{{"name": "박시형", "type": "person", "confidence": 0.9}}]}}

User: "direction 관련 작업중 뭔지 알아?"
→ {{"entities": [{{"name": "direction", "type": "tech", "confidence": 0.8}}]}}

User: "그냥 확인해봐"
→ {{"entities": []}}

대화:
User: {user}
Assistant: {assistant}

출력 형식:
{{"entities": [{{"name": "엔티티명", "type": "person|team|issue|tech|project|org", "confidence": 0.0-1.0}}]}}"""

_EXTRACT_MAX_CHARS = 1500


# ── 불용어/블랙리스트 ──

_GENERIC_NOUN_BLACKLIST = frozenset({
    "코드", "자체", "부분", "상태", "방법", "내용", "결과", "문제", "경우", "이유",
    "기준", "차이", "종료", "시작", "준비", "확인", "이관", "분석", "동작", "응답",
    "버전", "구조", "설정", "위치", "이름", "번호", "개수", "크기", "길이", "높이",
    "유형", "형태", "종류", "단계", "수준", "범위", "목적", "용도", "기능", "역할",
    "작업", "처리", "과정", "결과", "정보", "데이터", "시스템", "서버", "파일", "경로",
    "방식", "순서", "시점", "기간", "비율", "값", "항목", "요소", "요청", "사항",
    "사용", "필요", "가능", "관련", "해당", "주요", "전체", "개별", "기본", "최신",
    "대충", "거", "중", "등", "것",
    "지금", "이거", "저거", "그냥", "근데", "그래서", "있는", "같은", "이런",
    "저런", "그런", "다시", "좀", "더", "안", "아직", "이미", "바로",
    "정말", "진짜", "아마", "혹시", "만약", "왜", "어떻게", "언제", "어디",
    "거기", "여기", "저기", "내가", "네가", "우리", "그들",
    "댓글", "피드백", "이전글", "다음글", "오전", "오후", "목차", "색인",
    "더보기", "접기", "펼치기", "공유", "인쇄", "복사", "검색",
    "위키", "독스", "키워드", "플러그인", "프레임워크", "컨테이너", "인스턴스",
    "리소스", "레포지토리", "레포", "커밋", "브랜치", "이슈", "프로젝트",
})

_HADA_PATTERN = re.compile(r'.*(?:확인|이관|분석|동작|응답|생성|삭제|수정|조회|검색|실행|처리|설정|변경|추가|제거|연결|해제|시작|종료|완료|진행|요청|등록|발급|갱신|승인|거부|취소|선택|변환|이동|복사|적용|할당|해석|판단|인식|탐지|추적|필터링|모니터링|캐싱|인덱싱)$')

_EN_STOPWORDS = frozenset({
    "try", "except", "raise", "return", "yield", "import", "from", "class", "def",
    "with", "async", "await", "pass", "break", "continue", "lambda", "global",
    "none", "true", "false", "self", "cls",
    "get", "set", "put", "add", "run", "use", "make", "take", "give", "find",
    "call", "send", "read", "write", "load", "save", "open", "close", "start",
    "stop", "end", "new", "old", "next", "prev", "back", "front", "top", "bottom",
    "left", "right", "up", "down", "in", "out", "on", "off", "over", "under",
    "sync", "turn", "post", "push", "pull", "fetch", "init", "reset", "clear",
    "update", "delete", "insert", "select", "check", "test", "debug", "build",
    "deploy", "release", "merge", "branch", "commit",
    "agent", "model", "tool", "task", "job", "work", "info", "data", "item",
    "list", "map", "type", "name", "id", "key", "value", "result",
    "error", "warn", "log", "trace", "event", "handler",
    "callback", "request", "response", "input", "output", "config", "option",
    "manager", "provider", "server", "client", "plugin", "module", "package",
    "memory", "cache", "store", "index", "token", "session", "context",
    "message", "content", "format", "version", "status", "mode", "size",
    "length", "count", "total", "range", "limit", "offset", "page",
    "prefetch", "activated", "initialize", "running", "pending", "completed",
})

# ── 품질 게이트 ──

_VALID_ENTITY_TYPES = frozenset({
    "person", "team", "issue", "tech", "project", "org",
    "organization", "concept", "artifact", "method", "event",
    "location", "data",
})

_KOR_NOISE_RE = re.compile(
    r'(?:'
    r'^(?:는|은|이|가|을|를|에|에서|으로|로|와|과|의|도|만|까지|부터|처럼|같이|마다|마저|조차|밖에|뿐|씩|말고|외에|이외|대로|더러|보고|하고|라서|니까|므로|지만|는데|러|려|며|면서|니|네|라|자|져|고|게|기|도|야|요|죠|쥬|습|ㅂ|다|까|지|세|셔|소|오|쇼|주|주이|리라)$'
    r'|^(?:음|함|됨|됐음|했음|임|댐|셈|겸|것|거|게|뎌|져|죠|든|든지|든가|던|더|던가|던지)$'
    r'|^(?:쪽|측|관|건|점|때|중|등|및|외|내|상|하|식|류|편|장|권|면|번|차|회|배|분|위|아래|앞|뒤|옆|안|밖)$'
    r')'
)

_NUMERIC_ONLY_RE = re.compile(r'^[\d,.\s]+(년|월|일|시|분|초|개|건|명|대|번|차|회|배|분|위)?$')


# ── 추출 함수 ──

def extract_entities_llm(user_content: str, assistant_content: str) -> list[dict]:
    """GLM-5.1-Instant로 의미있는 엔티티 추출 (1~2초)"""
    try:
        from openai import OpenAI
        from ...core.common.api import load_llm_credentials

        api_key, api_base = load_llm_credentials()
        if not api_key:
            return []

        client = OpenAI(api_key=api_key, base_url=api_base)
        u = user_content[:_EXTRACT_MAX_CHARS]
        a = assistant_content[:_EXTRACT_MAX_CHARS]
        prompt = _EXTRACT_PROMPT.format(user=u, assistant=a)

        resp = client.chat.completions.create(
            model="GLM-5.1-Instant",
            messages=[{"role": "user", "content": prompt}],
            max_tokens=256,
            temperature=0.1,
        )

        raw = resp.choices[0].message.content.strip()
        if "```" in raw:
            code_match = re.search(r"```(?:json)?\s*\n?(.*?)\n?```", raw, re.DOTALL)
            if code_match:
                raw = code_match.group(1).strip()
        if raw:
            _json_match = re.search(r'\{"entities"\s*:\s*\[.*?\]\s*\}', raw, re.DOTALL)
            if _json_match:
                raw = _json_match.group(0)

        parsed = json.loads(raw)
        entities = parsed.get("entities", [])
        if isinstance(entities, list):
            result = []
            for e in entities:
                if not isinstance(e, dict) or not e.get("name"):
                    continue
                if "confidence" not in e:
                    e["confidence"] = 1.0
                else:
                    try:
                        e["confidence"] = float(e["confidence"])
                    except (ValueError, TypeError):
                        e["confidence"] = 0.5
                result.append(e)
            return result

    except Exception as e:
        logger.info(f"LLM 엔티티 추출 실패 (폴백): {e}")

    return []


def extract_entities_mecab(user_content: str, assistant_content: str) -> list[dict]:
    """형태소 분석 기반 명사 추출 (1차, 빠름, MeCab/Kiwi 자동 폴백)
    
    핵심: MeCab parse()의 Span 정보로 인접 토큰을 합쳐 복합명사 복원
    """
    entities = []

    # 1. 이슈 ID 패턴
    for m in re.finditer(r'\b(SW[12]-\d+|IT-\d+|HR-\d+|PD-\d+)\b', user_content):
        entities.append({"name": m.group(1), "type": "issue"})

    # 2. MeCab parse() 기반 복합명사 복원
    try:
        for text in [user_content, assistant_content]:
            if not text or len(text.strip()) < 2:
                continue
            
            if _USE_KIWI:
                _extract_from_pos_tags(text, entities)
                continue
            
            m = _get_mecab()
            morphs = list(m.parse(text))
            consumed = set()
            
            for i, morph in enumerate(morphs):
                if i in consumed:
                    continue
                
                pos = morph.feature.pos
                surface = morph.surface
                end = morph.span.end
                
                # SL(영어) 시작: 복합명사 복원
                if pos == 'SL':
                    composite = surface
                    etype = "tech"
                    j = i + 1
                    while j < len(morphs):
                        nxt = morphs[j]
                        if nxt.feature.pos == 'SY' and nxt.surface in ('-', '.', '_'):
                            if j+1 < len(morphs) and morphs[j+1].feature.pos in ('SN', 'SL'):
                                composite += nxt.surface + morphs[j+1].surface
                                consumed.update([j, j+1])
                                j += 2
                                continue
                        elif nxt.feature.pos == 'SN' and nxt.span.start == end:
                            composite += nxt.surface
                            end = nxt.span.end
                            consumed.add(j)
                            j += 1
                            continue
                        break
                    
                    if composite.lower() in _EN_STOPWORDS:
                        continue
                    if len(composite) < 3:
                        continue
                    if any(e["name"] == composite for e in entities):
                        continue
                    etype = "org" if len(composite) > 3 else "tech"
                    entities.append({"name": composite, "type": etype})
                    continue
                
                # SN(숫자) 시작: 복합명사 복원
                if pos == 'SN':
                    composite = surface
                    etype = "data"
                    is_pure_number = True
                    j = i + 1
                    while j < len(morphs):
                        nxt = morphs[j]
                        if nxt.feature.pos == 'SY' and nxt.surface in ('-', '.', '_'):
                            if j+1 < len(morphs) and morphs[j+1].feature.pos in ('SN', 'SL'):
                                composite += nxt.surface + morphs[j+1].surface
                                is_pure_number = False
                                consumed.update([j, j+1])
                                j += 2
                                continue
                        elif nxt.feature.pos in ('NNG', 'NNP', 'NNBC') and nxt.span.start == end:
                            composite += nxt.surface
                            is_pure_number = False
                            if nxt.feature.pos in ('NNG', 'NNP'):
                                etype = "artifact"
                            else:
                                etype = "data"
                            end = nxt.span.end
                            consumed.add(j)
                            j += 1
                            continue
                        elif nxt.feature.pos == 'SL' and nxt.span.start == end:
                            composite += nxt.surface
                            is_pure_number = False
                            etype = "tech"
                            end = nxt.span.end
                            consumed.add(j)
                            j += 1
                            continue
                        break
                    
                    if any(e["name"] == composite for e in entities):
                        continue
                    if is_pure_number:
                        continue
                    else:
                        entities.append({"name": composite, "type": etype})
                    continue
                
                # NNP(고유명사)
                if pos == 'NNP':
                    if surface in _GENERIC_NOUN_BLACKLIST:
                        continue
                    if any(e["name"] == surface for e in entities):
                        continue
                    entities.append({"name": surface, "type": "person"})
                    continue
                
                # NNG(일반명사): 3단계 필터
                if pos == 'NNG':
                    if surface in _GENERIC_NOUN_BLACKLIST:
                        continue
                    if _HADA_PATTERN.match(surface):
                        continue
                    if len(surface) < 3:
                        continue
                    if any(e["name"] == surface for e in entities):
                        continue
                    entities.append({"name": surface, "type": "concept"})
                    continue
        
    except Exception as e:
        logger.warning(f"MeCab 추출 실패: {e}")

    return entities


def _extract_from_pos_tags(text: str, entities: list[dict]) -> None:
    """Kiwi 폴백 시: 기존 _pos_tag 방식 (Span 없이, 단순 필터만)"""
    for word, tag in _pos_tag(text):
        if tag not in ('NNG', 'NNP', 'SL', 'SN'):
            continue
        if len(word) < 2:
            continue
        if any(e["name"] == word for e in entities):
            continue
        if tag == 'SN':
            continue
        if tag == 'SL':
            if word.lower() in _EN_STOPWORDS:
                continue
            if len(word) < 3:
                continue
            etype = "org" if len(word) > 3 else "tech"
            entities.append({"name": word, "type": etype})
            continue
        if tag == 'NNP':
            if word in _GENERIC_NOUN_BLACKLIST:
                continue
            entities.append({"name": word, "type": "person"})
            continue
        # NNG
        if word in _GENERIC_NOUN_BLACKLIST:
            continue
        if _HADA_PATTERN.match(word):
            continue
        if len(word) < 3:
            continue
        entities.append({"name": word, "type": "concept"})


# ── 품질 게이트 + 삽입 ──

def insert_entities(entities: list[dict], graph_store, existing_names: set[str] | None = None,
                    source: str = "hermes", session_id: str = "unknown") -> int:
    """KG에 엔티티 삽입 (중복 스킵 + 품질 게이트). 삽입된 수 반환.
    
    Args:
        entities: 추출된 엔티티 리스트
        graph_store: GraphStore 구현체 (insert_entity 메서드 필요)
        existing_names: 기존 엔티티 이름 집합 (None이면 자동 조회)
        source: 출처 ("hermes_sync" | "hermes_memory" | "hermes")
        session_id: 세션 ID
    
    Returns:
        삽입된 엔티티 수
    """
    if not entities:
        return 0

    G = graph_store.get_graph()
    if G is None:
        return 0

    if existing_names is None:
        existing = {graph_store.get_graph().nodes[n].get("entity_id", str(n)) for n in G.nodes()}
    else:
        existing = set(existing_names)
    
    inserted = 0
    for e in entities:
        name = e.get("name", "").strip()
        etype = e.get("type", "unknown")
        confidence = e.get("confidence", 1.0)

        # 기본 검증
        if not name or name in existing:
            continue

        # 길이 검증
        has_korean = bool(re.search(r'[가-힣]', name))
        if has_korean and len(name) < 3:
            logger.debug(f"게이트: 한국어 3글자 미만 스킵 '{name}'")
            continue
        if len(name) < 2:
            continue

        # Confidence 게이트 (LLM 추출 시)
        if source in ("hermes_sync", "hermes_memory") and confidence < 0.7:
            logger.debug(f"게이트: low confidence({confidence:.1f}) 스킵 '{name}'")
            continue

        # Entity type 검증
        if etype not in _VALID_ENTITY_TYPES:
            logger.debug(f"게이트: invalid type '{etype}' 스킵 '{name}'")
            continue
        if source == "hermes_sync" and etype == "unknown":
            logger.debug(f"게이트: unknown+sync 스킵 '{name}'")
            continue

        # 블랙리스트
        if name in _GENERIC_NOUN_BLACKLIST:
            logger.debug(f"게이트: 블랙리스트 스킵 '{name}'")
            continue

        # 한국어 조사/어미/찌꺼기 정규식
        if has_korean and _KOR_NOISE_RE.match(name):
            logger.debug(f"게이트: 조사/어미 패턴 스킵 '{name}'")
            continue

        # 숫자-only 차단
        if _NUMERIC_ONLY_RE.match(name):
            logger.debug(f"게이트: 숫자-only 스킵 '{name}'")
            continue

        # 네비게이션 패턴
        if re.match(r'^\d{1,2}-\d{2}\.', name):
            logger.debug(f"게이트: 네비게이션 패턴 스킵 '{name}'")
            continue

        # 날짜 찌꺼기
        if re.search(r'\d{4}년.*\d+월.*\d+일', name):
            logger.debug(f"게이트: 날짜 찌꺼기 스킵 '{name}'")
            continue

        # 통과: 삽입
        _sid = session_id if isinstance(session_id, str) else "unknown"
        desc = f"From Hermes conversation ({_sid[:8]}) [confidence={confidence:.1f}]"
        graph_store.insert_entity(name, etype, desc, origin=source)
        existing.add(name)
        inserted += 1
        logger.info(f"삽입 '{name}' ({etype}, conf={confidence:.1f})")

    return inserted
