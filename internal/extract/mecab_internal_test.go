package extract

import (
	"os/exec"
	"strings"
	"testing"
)

func skipIfNoMecab(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("mecab"); err != nil {
		t.Skip("skipping: mecab not found in PATH")
	}
}

func TestMeCabExtractor_BasicKorean(t *testing.T) {
	skipIfNoMecab(t)

	e := NewMecabExtractor("")
	result, err := e.Extract("박시형은 로봇축구 선수다")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Method != "mecab" {
		t.Errorf("expected method=mecab, got %s", result.Method)
	}
	if result.Count == 0 {
		t.Fatal("expected at least one entity, got 0")
	}

	found := false
	for _, ent := range result.Entities {
		if ent.Name == "박시형" {
			found = true
			// 박시형 should be tagged as NNP (proper noun / person name)
			if ent.Type != "proper_noun" && ent.Type != "person" {
				t.Logf("박시형 type=%s (expected proper_noun or person)", ent.Type)
			}
			break
		}
	}
	if !found {
		t.Errorf("expected entity '박시형' not found; entities: %v", result.Entities)
	}

	// Log all entities for visibility
	names := make([]string, len(result.Entities))
	for i, ent := range result.Entities {
		names[i] = ent.Name + "(" + ent.Type + ")"
	}
	t.Logf("extracted: %v", names)
}

func TestMeCabExtractor_MultipleEntities(t *testing.T) {
	skipIfNoMecab(t)

	e := NewMecabExtractor("")
	result, err := e.Extract("김철수와 이영희는 서울에서 만났다")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Count < 2 {
		t.Errorf("expected at least 2 entities, got %d; entities: %v", result.Count, result.Entities)
	}

	names := make([]string, len(result.Entities))
	for i, ent := range result.Entities {
		names[i] = ent.Name + "(" + ent.Type + ")"
	}
	t.Logf("extracted entities: %v", names)
}

func TestMeCabExtractor_NoEntity(t *testing.T) {
	skipIfNoMecab(t)

	e := NewMecabExtractor("")
	// Pure Korean general nouns — these are still nouns (NNG), so MeCab will extract them
	result, err := e.Extract("사과 배 포도 감 귤")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	t.Logf("general-noun sentence entities: %v (count=%d)", result.Entities, result.Count)
}

func TestMeCabExtractor_InvalidInput(t *testing.T) {
	skipIfNoMecab(t)

	e := NewMecabExtractor("")

	result, err := e.Extract("")
	if err != nil {
		t.Fatalf("unexpected error on empty input: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result for empty input")
	}
	if result.Count != 0 {
		t.Errorf("expected 0 entities for empty input, got %d", result.Count)
	}
}

func TestMeCabExtractor_Fallback(t *testing.T) {
	// Test that fallback heuristic is used when MeCab is not available.
	// We set an invalid mecabPath so the subprocess call fails.
	e := NewMecabExtractorWithPath("/nonexistent/path/to/mecab")

	result, err := e.Extract("박시형은 로봇축구 선수다")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	// When MeCab fails, it should fall back to heuristic extraction
	// Heuristic extracts Korean runs, so we should still get something
	if result.Count == 0 {
		t.Error("fallback heuristic should extract at least one entity")
	}

	// Check that heuristic entities have the expected source
	found := false
	for _, ent := range result.Entities {
		if strings.Contains(ent.Name, "박시형") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected heuristic to extract entity containing '박시형'; entities: %v", result.Entities)
	}
	t.Logf("fallback entities: %v (count=%d)", result.Entities, result.Count)
}

// --- Unit tests for internal helper functions (no MeCab dependency) ---

func TestExtractKoreanRuns(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantAny  []string // must contain these substrings
		minCount int
	}{
		{
			name:     "basic korean sentence",
			input:    "박시형은 로봇축구 선수다",
			wantAny:  []string{"박시형"},
			minCount: 1,
		},
		{
			name:     "empty string",
			input:    "",
			wantAny:  nil,
			minCount: 0,
		},
		{
			name:     "single korean char — too short",
			input:    "가",
			wantAny:  nil,
			minCount: 0,
		},
		{
			name:     "mixed korean and english",
			input:    "MeCab은 형태소 분석기다",
			wantAny:  []string{"형태소", "분석기"},
			minCount: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractKoreanRuns(tt.input)
			if len(got) < tt.minCount {
				t.Errorf("extractKoreanRuns(%q) = %v, want at least %d results", tt.input, got, tt.minCount)
			}
			for _, want := range tt.wantAny {
				found := false
				for _, g := range got {
					if strings.Contains(g, want) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("extractKoreanRuns(%q) = %v, want result containing %q", tt.input, got, want)
				}
			}
		})
	}
}

func TestExtractCapitalized(t *testing.T) {
	result := extractCapitalized("Alice and Bob went to Paris")
	names := make([]string, len(result))
	for i, e := range result {
		names[i] = e.Name
	}

	// Alice, Bob, Paris should be extracted as capitalized
	for _, want := range []string{"Alice", "Bob", "Paris"} {
		found := false
		for _, n := range names {
			if n == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected %q in extracted entities, got %v", want, names)
		}
	}
}

func TestExtractPatterns(t *testing.T) {
	result := extractPatterns("upgraded from v1.0.0 to v2.3.4")
	if len(result) < 2 {
		t.Errorf("expected at least 2 version entities, got %d: %v", len(result), result)
	}
}

func TestParseMeCabOutput(t *testing.T) {
	e := NewMecabExtractor("")

	// Simulate MeCab output from mecab-ko-dic
	output := `박시형	NNP,인명,T,박시형,*,*,*,*
은	JX,*,T,은,*,*,*,*
로봇	NNG,*,T,로봇,*,*,*,*
축구	NNG,*,F,축구,*,*,*,*
선수	NNG,*,F,선수,*,*,*,*
다	VCP+EC,*,F,다,Inflect,VCP,EC,이/VCP/*+다/EC/*
EOS
`

	entities := e.parseMeCabOutput(output)

	if len(entities) == 0 {
		t.Fatal("expected entities from MeCab output, got none")
	}

	// Should contain: 박시형(NNP/인명), 로봇(NNG), 축구(NNG), 선수(NNG)
	expectedNouns := map[string]bool{"박시형": false, "로봇": false, "축구": false, "선수": false}
	for _, ent := range entities {
		if _, ok := expectedNouns[ent.Name]; ok {
			expectedNouns[ent.Name] = true
		}
	}
	for name, found := range expectedNouns {
		if !found {
			t.Errorf("expected noun %q not found in parsed entities: %v", name, entities)
		}
	}

	// 박시형 should be typed as "person" (NNP + 인명 subtype)
	for _, ent := range entities {
		if ent.Name == "박시형" && ent.Type != "person" {
			t.Errorf("박시형: expected type=person, got %s", ent.Type)
		}
	}
}

// 16. TestMeCabExtractor_ConfidenceField — MeCab 추출 결과의 Confidence=0, Tier=3 확인
func TestMeCabExtractor_ConfidenceField(t *testing.T) {
	e := NewMecabExtractor("")

	// Simulate MeCab output
	output := `박시형	NNP,인명,T,박시형,*,*,*,*
로봇	NNG,*,T,로봇,*,*,*,*
EOS
`
	entities := e.parseMeCabOutput(output)
	if len(entities) == 0 {
		t.Fatal("expected entities from MeCab output")
	}

	for _, ent := range entities {
		// parseMeCabOutput sets Confidence=0 and Tier=3
		if ent.Confidence != 0 {
			t.Errorf("expected Confidence=0 for MeCab entity %q, got %f", ent.Name, ent.Confidence)
		}
		if ent.Tier != 3 {
			t.Errorf("expected Tier=3 for MeCab entity %q, got %d", ent.Name, ent.Tier)
		}
		if ent.Source != "mecab" {
			t.Errorf("expected Source=mecab for MeCab entity %q, got %s", ent.Name, ent.Source)
		}
	}
}

// 17. TestMeCabExtractor_HeuristicConfidence — 폴백 시 Confidence=0.15, Tier=4, Source=heuristic
func TestMeCabExtractor_HeuristicConfidence(t *testing.T) {
	// Use nonexistent mecabPath to force heuristic fallback
	e := NewMecabExtractorWithPath("/nonexistent/path/to/mecab")

	result, err := e.Extract("박시형은 로봇축구 선수다")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// When MeCab subprocess fails, heuristic fallback entities should have:
	// Confidence=0.15, Tier=4, Source=heuristic
	for _, ent := range result.Entities {
		if ent.Source == "heuristic" {
			if ent.Confidence != 0.15 {
				t.Errorf("heuristic entity %q: expected Confidence=0.15, got %f", ent.Name, ent.Confidence)
			}
			if ent.Tier != 4 {
				t.Errorf("heuristic entity %q: expected Tier=4, got %d", ent.Name, ent.Tier)
			}
		}
	}

	// Verify at least one heuristic entity exists
	foundHeuristic := false
	for _, ent := range result.Entities {
		if ent.Source == "heuristic" && ent.Tier == 4 && ent.Confidence == 0.15 {
			foundHeuristic = true
			break
		}
	}
	if !foundHeuristic {
		t.Errorf("expected at least one heuristic entity with Confidence=0.15, Tier=4; got: %v", result.Entities)
	}
}
