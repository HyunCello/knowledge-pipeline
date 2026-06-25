package ingest

import (
	"fmt"
	"testing"
)

func TestKoreanNormalizerDebug(t *testing.T) {
	n := NewKoreanNameNormalizer()
	
	testCases := []string{"유현쌤", "유현", "김유현", "기훈이형", "기훈", "강기훈", "호정님", "호정", "김호정", "영훈씨", "영훈", "천영훈", "승환쿤", "승환", "정승환"}
	
	for _, tc := range testCases {
		normalized, changed := n.Normalize(tc)
		t.Logf("  %-10s → %-10s (changed=%v)\n", tc, normalized, changed)
		fmt.Printf("  %-10s → %-10s (changed=%v)\n", tc, normalized, changed)
	}
}

func TestFuzzyMatchDebug(t *testing.T) {
	f := NewFuzzyMatcher()
	n := NewKoreanNameNormalizer()
	
	query := "유현"
	candidates := []string{"유현", "김유현", "도현구", "박시형", "천영훈"}
	
	best, score := f.BestMatch(query, candidates)
	t.Logf("BestMatch(%q, candidates) = %q, %.3f", query, best, score)
	fmt.Printf("BestMatch(%q, candidates) = %q, %.3f\n", query, best, score)
	
	normalized, _ := n.Normalize("유현쌤")
	t.Logf("Normalize(유현쌤) = %q", normalized)
	fmt.Printf("Normalize(유현쌤) = %q\n", normalized)
	best2, score2 := f.BestMatch(normalized, candidates)
	t.Logf("BestMatch(%q, candidates) = %q, %.3f", normalized, best2, score2)
	fmt.Printf("BestMatch(%q, candidates) = %q, %.3f\n", normalized, best2, score2)
}

func TestResolveWithContextDebug(t *testing.T) {
	r := NewEntityResolver()
	
	r.RegisterStructuredPerson("김유현", "slack://user/U081FQT6ZB5", "uuid-김유현", []string{"yuhyunkim", "유현"})
	r.RegisterStructuredPerson("도현구", "slack://user/U081NNRDTJS", "uuid-도현구", []string{"현구"})
	r.RegisterStructuredPerson("강기훈", "slack://user/U082WC6FZA4", "uuid-강기훈", []string{"gh.kang", "기훈"})
	r.RegisterStructuredPerson("천영훈", "slack://user/U0827J85M0A", "uuid-천영훈", []string{"영훈"})
	r.RegisterStructuredPerson("김호정", "slack://user/U09L47MEUNN", "uuid-김호정", []string{"호정"})
	r.RegisterStructuredPerson("정승환", "slack://user/U09GT5HB2EA", "uuid-정승환", []string{"승환"})
	
	testCases := []string{
		"김유현", "유현", "유현쌤", "유현이", "유현이형", "유현쿤", "유현샘", "현첼로님",
		"도현구", "현구", "현구씨",
		"강기훈", "기훈", "기훈이형",
		"천영훈", "영훈", "영훈씨",
		"김호정", "호정", "호정님", "호정쌤",
		"정승환", "승환", "승환쿤",
	}
	
	ctx := &ResolveContext{
		Source:     "slack",
		SourceID:   "test-channel",
		References: map[string]string{
			"김유현": "slack://user/U081FQT6ZB5",
			"도현구": "slack://user/U081NNRDTJS",
		},
	}
	
	for _, tc := range testCases {
		canonical, found, assurance := r.ResolveWithContext(tc, ctx)
		status := "❌"
		if found {
			status = "✅"
		}
		fmt.Printf("  %-10s → %-20s found=%v assurance=%d %s\n", tc, canonical, found, assurance, status)
	}
}
