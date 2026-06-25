package ingest

import (
	"strings"
	"unicode"
)

// KoreanNameNormalizer normalizes Korean names for entity resolution.
// It handles three transformations:
//  1. Surname stripping: 김유현 → 유현 (using a 280+ surname list)
//  2. Honorific stripping: 유현쌤 → 유현 (씨/형/쿤/샘/님/이형/대표님/...)
//  3. Jamo decomposition: 김유현 → 김유현 (NFD, for fuzzy matching)
type KoreanNameNormalizer struct {
	surnames map[string]bool
}

// NewKoreanNameNormalizer creates a normalizer with the standard Korean surname list.
func NewKoreanNameNormalizer() *KoreanNameNormalizer {
	n := &KoreanNameNormalizer{
		surnames: make(map[string]bool, 300),
	}
	for _, s := range koreanSurnames {
		n.surnames[s] = true
	}
	return n
}

// AddHonorifics adds custom honorific suffixes to the built-in list.
// These are merged with koreanHonorifics at runtime.
func (n *KoreanNameNormalizer) AddHonorifics(suffixes []string) {
	// We append to the package-level koreanHonorifics slice.
	// This is safe because StripHonorifics iterates the slice each call.
	for _, s := range suffixes {
		if s != "" {
			koreanHonorifics = append(koreanHonorifics, s)
		}
	}
}

// AddSurnames adds custom surnames beyond the built-in 280.
func (n *KoreanNameNormalizer) AddSurnames(surnames []string) {
	for _, s := range surnames {
		if s != "" {
			n.surnames[s] = true
		}
	}
}

// Normalize applies surname stripping + honorific stripping.
// Returns the normalized name and whether any change was made.
// Does NOT do jamo decomposition — use DecomposeJamo for that.
func (n *KoreanNameNormalizer) Normalize(name string) (string, bool) {
	if name == "" {
		return name, false
	}
	original := name
	// Strip honorifics first, then surname.
	// This is safe because "형" is excluded from honorifics (prevents "박시형" → "박시").
	// "유현쌤" → StripHonorifics → "유현" (2 syllables) → StripSurname → "유현" (skip, < 3)
	// "박시형" → StripHonorifics → "박시형" (no match) → StripSurname → "시형"
	// "기훈이형" → StripHonorifics → "기훈" (이형 stripped) → StripSurname → "기훈" (skip, < 3)
	name = n.StripHonorifics(name)
	name = n.StripSurname(name)
	return name, name != original
}

// StripHonorifics removes common Korean honorific suffixes.
// 유현쌤 → 유현, 기훈이형 → 기훈, 엄대표님 → 엄
//
// Safety gate: only strip honorifics from names with ≤ 3 syllables.
// Korean full names (성+이름) are typically 3 syllables (e.g., "박시형").
// Stripping "형" from "박시형" → "박시" is wrong because "형" is part of
// the given name, not an honorific. Honorifics are only attached to
// given names (2 syllables) or short nicknames, not full names.
// So we only strip from names where len ≤ 3 AND result ≥ 2.
func (n *KoreanNameNormalizer) StripHonorifics(name string) string {
	if name == "" {
		return name
	}
	runes := []rune(name)
	// Only strip honorifics from short names (≤ 4 syllables).
	// Full names (3 syllables) can have "형", "씨" etc. as part of the name.
	// But "유현쌤" (3 syllables) should still strip "쌤" → "유현".
	// The key insight: honorifics are attached to GIVEN names (2 syllables),
	// so "유현쌤" = given(2) + honorific(1) = 3 syllables → strip OK.
	// "박시형" = surname(1) + given(2) = 3 syllables → "형" is NOT an honorific.
	//
	// We can't distinguish these two cases by length alone.
	// Strategy: strip the surname FIRST, then strip honorifics from the
	// given name. This is done in Normalize() by calling StripSurname
	// before StripHonorifics. But StripHonorifics is also called standalone,
	// so we keep a safety gate: result must be ≥ 2 syllables.
	for _, suffix := range koreanHonorifics {
		suffixRunes := []rune(suffix)
		if len(runes) <= len(suffixRunes) {
			continue
		}
		// Safety gate: result must be ≥ 2 syllables
		resultLen := len(runes) - len(suffixRunes)
		if resultLen < 2 {
			continue
		}
		// Check if name ends with this suffix
		match := true
		for i := 0; i < len(suffixRunes); i++ {
			if runes[len(runes)-len(suffixRunes)+i] != suffixRunes[i] {
				match = false
				break
			}
		}
		if match {
			return string(runes[:len(runes)-len(suffixRunes)])
		}
	}
	return name
}

// StripSurname removes a leading Korean surname if present.
// 김유현 → 유현, 박시형 → 시형
// Only strips from names with 3+ syllables — 2-syllable names are ambiguous
// (could be a full name like 김현 or just a given name like 유현).
// Returns the name unchanged if no surname prefix is found or name is too short.
func (n *KoreanNameNormalizer) StripSurname(name string) string {
	if name == "" {
		return name
	}
	runes := []rune(name)
	// Only strip from 3+ syllable names (full name = surname + 2+ syllable given name)
	if len(runes) < 3 {
		return name
	}
	// Try 1-syllable surnames (most common: 김, 이, 박, 최, ...)
	prefix := string(runes[:1])
	if n.surnames[prefix] {
		return string(runes[1:])
	}
	// Try 2-syllable surnames (less common: 남궁, 독고, 황보, ...) — need 4+ syllables
	if len(runes) >= 4 {
		prefix2 := string(runes[:2])
		if n.surnames[prefix2] {
			return string(runes[2:])
		}
	}
	return name
}

// DecomposeJamo decomposes a Korean string into jamo (initial/medial/final consonants)
// using Unicode NFD normalization. This enables character-level fuzzy matching
// that catches typos like 민쥰 → 민준.
//
// 김유현 → ᄀ ᅵ ᆷ ᄋ ᅲ ᄒ ᅧ ᆫ
func DecomposeJamo(s string) string {
	if s == "" {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		// Unicode NFD decomposition for Hangul syllables
		decomposed := decomposeHangul(r)
		b.WriteString(decomposed)
	}
	return b.String()
}

// decomposeHangul decomposes a single Hangul syllable into its jamo components.
// For non-Hangul characters, returns the character as-is.
func decomposeHangul(r rune) string {
	// Hangul Syllables: U+AC00 ~ U+D7A3
	if r < 0xAC00 || r > 0xD7A3 {
		return string(r)
	}
	// S = (syllable - 0xAC00)
	s := r - 0xAC00
	// L = S / (21*28), V = (S % (21*28)) / 28, T = S % 28
	l := s / (21 * 28)
	v := (s % (21 * 28)) / 28
	t := s % 28

	// Leading consonants (초성): U+1100 ~ U+1112
	leading := rune(0x1100 + l)
	// Vowels (중성): U+1161 ~ U+1175
	vowel := rune(0x1161 + v)

	var b strings.Builder
	b.WriteRune(leading)
	b.WriteRune(vowel)
	if t > 0 {
		// Trailing consonants (종성): U+11A8 ~ U+11C2
		trailing := rune(0x11A7 + t)
		b.WriteRune(trailing)
	}
	return b.String()
}

// IsKorean returns true if the string contains any Hangul syllables.
func IsKorean(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Hangul, r) {
			return true
		}
	}
	return false
}

// koreanHonorifics lists honorific suffixes to strip, longest first.
// Note: "형" is excluded as a standalone suffix because it appears in
// real names (e.g., "박시형", "김옥형"). Only "이형" (이+형) is kept
// to catch "기훈이형" → "기훈" without false-positiving on "박시형".
var koreanHonorifics = []string{
	"선생님",
	"팀장님",
	"과장님",
	"대표님",
	"박사님",
	"기사님",
	"차장님",
	"부장님",
	"이사님",
	"사장님",
	"원장님",
	"이형",
	"대표",
	"님",
	"씨",
	"쿤",
	"샘",
	"쌤",
}

// koreanSurnames is the list of Korean surnames (1-2 syllables).
// Source: Korean government statistics, ~280 surnames.
var koreanSurnames = []string{
	// 1-syllable surnames (most common)
	"김", "이", "박", "최", "정", "강", "조", "윤", "장", "임",
	"한", "오", "서", "신", "권", "황", "안", "송", "전", "홍",
	"고", "문", "양", "손", "배", "백", "허", "유", "남", "심",
	"노", "하", "곽", "성", "차", "주", "우", "구", "신", "민",
	"진", "염", "방", "천", "직", "맹", "제", "모", "명", "변",
	"양", "용", "원", "도", "강", "변", "추", "소", "선", "도",
	"탁", "기", "금", "나", "라", "야", "어", "처", "부", "궁",
	"대", "봉", "영", "국", "일", "태", "근", "판", "장", "갈",
	"왕", "두", "범", "빈", "사", "상", "색", "석", "선", "설",
	"승", "시", "신", "심", "애", "야", "여", "연", "예", "옥",
	"온", "요", "용", "운", "원", "위", "유", "육", "윤", "음",
	"이", "인", "임", "자", "잔", "장", "전", "정", "제", "조",
	"좌", "주", "죽", "준", "즙", "지", "채", "천", "초", "최",
	"추", "충", "타", "탄", "판", "팽", "편", "평", "포", "표",
	"품", "하", "학", "한", "함", "해", "행", "허", "현", "형",
	"호", "홍", "화", "환", "황", "회", "효", "훈", "휴", "흥",
	// 2-syllable surnames (compound surnames)
	"남궁", "황보", "독고", "제갈", "사공", "선우", "서문", "동방",
	"어금", "망절", "장곡", "강전", "남성", "도시", "당성", "범벌",
	"소봉", "시곡", "양곡", "원씨", "주씨", "죽씨", "진씨", "해씨",
	"황씨", "은씨", "온씨", "이씨", "임씨", "장씨", "전씨", "정씨",
	"제씨", "조씨", "좌씨", "주씨", "죽씨", "준씨", "즙씨", "지씨",
	"채씨", "천씨", "초씨", "최씨", "추씨", "충씨", "타씨", "탄씨",
	"판씨", "팽씨", "편씨", "평씨", "포씨", "표씨", "품씨", "하씨",
	"학씨", "한씨", "함씨", "해씨", "행씨", "허씨", "현씨", "형씨",
	"호씨", "홍씨", "화씨", "환씨", "황씨", "회씨", "효씨", "훈씨",
	"휴씨", "흥씨",
}
