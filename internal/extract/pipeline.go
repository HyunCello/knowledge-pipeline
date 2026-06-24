package extract

import (
	"fmt"
	"log"
	"strings"
)

// PipelineExtractor implements a 2-tier NER pipeline:
//
//	Tier 1: GLiNER (HTTP :9999) — zero-shot, labels=person/org/tech/concept, threshold=0.4
//	Tier 2: Kiwi (HTTP :9998) — Korean morphological analyzer, NNP/NNG/SL
//
// MeCab tier removed (noise issue — "에", "플랫" etc).
// Merge strategy:
//   - GLiNER entities (tier 1) are always accepted (confidence ≥ threshold)
//   - Kiwi entities (tier 2) that don't overlap with tier 1 are added
//   - If a higher-tier entity has the same name, the lower-tier one is dropped
type PipelineExtractor struct {
	gliner *GlinerExtractor
	kiwi   *KiwiExtractor
}

// NewPipelineExtractor creates a 2-tier pipeline.
// Empty URLs use defaults: gliner=:9999, kiwi=:9998.
// Pass lazyStart=false for tests (disables auto server start).
func NewPipelineExtractor(glinerURL, kiwiURL string, lazyStart ...bool) *PipelineExtractor {
	ls := true
	if len(lazyStart) > 0 {
		ls = lazyStart[0]
	}
	pe := &PipelineExtractor{}
	if ls {
		pe.gliner = NewGlinerExtractor(glinerURL)
		pe.kiwi = NewKiwiExtractor(kiwiURL)
	} else {
		pe.gliner = NewGlinerExtractor(glinerURL, WithLazyStart(false))
		pe.kiwi = NewKiwiExtractor(kiwiURL, false)
	}
	return pe
}

func (e *PipelineExtractor) Name() string { return "pipeline" }

// Extract runs the 2-tier pipeline with cascading merge.
func (e *PipelineExtractor) Extract(text string) (*ExtractResult, error) {
	if text == "" {
		return &ExtractResult{Method: "pipeline"}, nil
	}

	// --- Tier 1: GLiNER ---
	var tier1 []Entity
	if e.gliner != nil {
		r, err := e.gliner.Extract(text)
		if err != nil {
			log.Printf("[pipeline] tier1 gliner failed: %v — skipping", err)
		} else if r != nil {
			tier1 = r.Entities
		}
	}

	// --- Tier 2: Kiwi ---
	var tier2 []Entity
	if e.kiwi != nil {
		r, err := e.kiwi.Extract(text)
		if err != nil {
			log.Printf("[pipeline] tier2 kiwi failed: %v — skipping", err)
		} else if r != nil {
			tier2 = r.Entities
		}
	}

	// --- Merge: GLiNER priority, Kiwi fills gaps ---
	merged := mergeTiers(tier1, tier2)

	return &ExtractResult{
		Entities: merged,
		Method:   "pipeline",
		Count:    len(merged),
	}, nil
}

// mergeTiers merges entity tiers with GLiNER priority.
// Kiwi entities that overlap with GLiNER entities are dropped.
func mergeTiers(tier1, tier2 []Entity) []Entity {
	seen := make(map[string]bool)
	var merged []Entity

	// GLiNER first (higher confidence)
	for _, e := range tier1 {
		key := strings.ToLower(e.Name)
		if !seen[key] {
			seen[key] = true
			merged = append(merged, e)
		}
	}

	// Kiwi — only add if not already seen
	for _, e := range tier2 {
		key := strings.ToLower(e.Name)
		if !seen[key] {
			seen[key] = true
			merged = append(merged, e)
		}
	}

	return merged
}

// PostProcess cleans up NER entities: strip Korean particles, filter noise, filter stopwords.
func PostProcess(entities []Entity) []Entity {
	var result []Entity
	for _, e := range entities {
		name := stripJosa(e.Name)
		if len([]rune(name)) < 2 {
			continue
		}
		// Filter out common stopwords that NER picks up as nouns
		if isStopword(name) {
			continue
		}
		e.Name = name
		result = append(result, e)
	}
	return result
}

// nerStopwords are common nouns/particles that NER picks up but are not meaningful entities.
// These are generic words that appear frequently in Korean text but carry no entity meaning.
var nerStopwords = map[string]bool{
	// Korean common nouns / adverbs / particles
	"채널": true, "팀": true, "원래": true, "정도": true, "경우": true, "부분": true,
	"내용": true, "이야기": true, "오늘": true, "어제": true, "내일": true,
	"지금": true, "그냥": true, "진짜": true, "혹시": true, "이거": true,
	"저거": true, "그거": true, "여기": true, "저기": true, "거기": true,
	"사람": true, "메시지": true, "대화": true, "문제": true, "상황": true,
	"시간": true, "날짜": true, "이름": true, "번호": true, "연락": true,
	"작업": true, "업무": true, "회의": true, "보고": true, "요청": true,
	"확인": true, "설정": true, "사용": true, "설치": true, "실행": true,
	"결과": true, "오류": true, "버전": true, "업데이트": true, "변경": true,
	"추가": true, "삭제": true, "수정": true, "정리": true, "공유": true,
	"영상": true, "사진": true, "파일": true, "데이터": true, "코드": true,
	"기능": true, "구조": true, "방식": true, "방법": true,
	"정보": true, "자료": true, "문서": true, "페이지": true, "링크": true,
	"주소": true, "위치": true, "시작": true, "완료": true, "진행": true,
	"계획": true, "목표": true, "필요": true, "중요": true, "관련": true,
	"모든": true, "각각": true, "서로": true, "함께": true, "다시": true,
	"먼저": true, "그다음": true, "마지막": true, "처음": true, "끝": true,
	"도움": true, "감사": true, "수고": true, "안녕": true, "반갑": true,
	// English common words
	"team": true, "channel": true, "message": true, "today": true,
	"yesterday": true, "tomorrow": true, "now": true, "here": true,
	"there": true, "this": true, "that": true, "thing": true, "stuff": true,
	"work": true, "task": true, "issue": true, "error": true, "version": true,
	"update": true, "change": true, "add": true, "remove": true, "fix": true,
	"file": true, "data": true, "code": true, "link": true, "page": true,
	"control": true, "test": true, "run": true, "start": true, "end": true,
	"help": true, "thanks": true, "hello": true, "hi": true, "ok": true,
	"yes": true, "no": true, "true": true, "false": true, "null": true,
}

func isStopword(name string) bool {
	return nerStopwords[strings.ToLower(name)]
}

// stripJosa removes Korean particles from entity names.
func stripJosa(text string) string {
	josaMulti := []string{
		"에서는", "에게는", "한테는", "으로는", "로는",
		"에서", "에게서", "한테서", "으로", "로써", "로서",
		"에게", "한테", "께서", "께",
		"이며", "이고", "이라", "이라서", "이어서",
	}
	josaSingle := []string{
		"은", "는", "이", "가", "을", "를", "의", "에", "로", "와", "과", "도", "만",
	}

	// Complex josa first (longest match)
	for _, j := range josaMulti {
		if strings.HasSuffix(text, j) && len([]rune(text)) > len([]rune(j))+1 {
			text = strings.TrimSuffix(text, j)
			return text
		}
	}

	// Single char josa
	for _, j := range josaSingle {
		if strings.HasSuffix(text, j) && len([]rune(text)) > 2 {
			text = strings.TrimSuffix(text, j)
			return text
		}
	}

	return text
}

// String returns a human-readable summary.
func (e *PipelineExtractor) String() string {
	return fmt.Sprintf("PipelineExtractor(gliner=%v, kiwi=%v)", e.gliner != nil, e.kiwi != nil)
}
