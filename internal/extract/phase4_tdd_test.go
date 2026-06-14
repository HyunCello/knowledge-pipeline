package extract

// Phase 4 TDD: MeCab 화이트리스트 + heuristic 노이즈 제거 검증

import (
	"testing"
)

// --- isNounTag 화이트리스트 검증 ---

func TestIsNounTag_Whitelist(t *testing.T) {
	// 허용: NNP, NNG, SL
	for _, tag := range []string{"NNP", "NNG", "SL"} {
		if !isNounTag(tag) {
			t.Errorf("isNounTag(%q) should be true", tag)
		}
	}
	// 전체 feature string 형태도 허용
	for _, feat := range []string{"NNP,인명,T,박시형,*,*,*,*", "NNG,*,T,로봇,*,*,*,*", "SL,*,*,MeCab,*,*,*,*"} {
		if !isNounTag(feat) {
			t.Errorf("isNounTag(%q) should be true", feat)
		}
	}
}

func TestIsNounTag_Rejected(t *testing.T) {
	// 거부: 조사, 어미, 수사, 의존명사, 동사 등
	for _, tag := range []string{"JKS", "JX", "JC", "EP", "EF", "EC", "NR", "NNBC", "VV", "VA", "MAG"} {
		if isNounTag(tag) {
			t.Errorf("isNounTag(%q) should be false (non-noun tag)", tag)
		}
	}
	// 빈 문자열
	if isNounTag("") {
		t.Error("isNounTag('') should be false")
	}
}

// --- extractKoreanRuns 노이즈 문제 확인 ---
// "에이로봇에서" → extractKoreanRuns가 "에이로봇에서" 통째로 반환
// 이건 MeCab 서버가 죽었을 때 heuristic 폴백으로 KG에 들어가는 노이즈 원인

func TestExtractKoreanRuns_NoisyOutput(t *testing.T) {
	// 이 테스트는 현재 extractKoreanRuns의 문제를 기록
	// "에이로봇에서" → ["에이로봇에서"] (조사 포함)
	// 원하는 결과: MeCab 서버가 정상이면 이 경로 자체를 안 거침
	result := extractKoreanRuns("에이로봇에서 로봇을 만든다")
	if len(result) == 0 {
		t.Fatal("expected at least one Korean run")
	}
	// 현재: "에이로봇에서"가 통째로 나옴 (노이즈)
	// 개선 방향: heuristic fallback은 최소한의 필터(길이 3+ 등) 적용
	// 하지만 근본 해결은 MeCab 서버가 항상 살아있게 하는 것
}

// --- Heuristic Korean run 최소 길이 3+ 필터 ---
// 2글자 한국어 명사("로봇", "축구")는 MeCab이 잡아야 하고,
// heuristic은 3글자 이상만 허용하여 노이즈 감소

func TestHeuristicMinLenKorean(t *testing.T) {
	e := NewMecabExtractorWithPath("/nonexistent/path/to/mecab")
	result, err := e.Extract("로봇 축구 대회 참가")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// heuristic Korean runs should only include 3+ char runs
	for _, ent := range result.Entities {
		if ent.Source == "heuristic" && ent.Type == "person_or_concept" {
			if len([]rune(ent.Name)) < 3 {
				t.Errorf("heuristic Korean entity %q is %d chars, should be filtered (min 3)", 
					ent.Name, len([]rune(ent.Name)))
			}
		}
	}
}

// --- nounType 매핑 검증 ---

func TestNounType_Mapping(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"NNP,인명,T,박시형,*,*,*,*", "person"},
		{"NNP,지명,T,서울,*,*,*,*", "location"},
		{"NNP,조직,T,삼성,*,*,*,*", "organization"},
		{"NNP", "proper_noun"},
		{"NNG", "common_noun"},
		{"SL", "loanword"},
		{"NNBC", "noun"},    // 비허용 태그 — fallback
		{"VV", "noun"},      // 동사 — fallback
		{"", "noun"},        // 빈값 — fallback
	}
	for _, tt := range tests {
		got := nounType(tt.input)
		if got != tt.want {
			t.Errorf("nounType(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

// --- Heuristic confidence 검증 ---
// heuristic 폴백 엔티티는 낮은 confidence(0.15)와 tier=4 가져야 함

func TestHeuristicConfidence(t *testing.T) {
	e := NewMecabExtractorWithPath("/nonexistent/path/to/mecab")
	result, err := e.Extract("로봇 축구 대회")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, ent := range result.Entities {
		if ent.Source == "heuristic" {
			if ent.Confidence != 0.15 {
				t.Errorf("heuristic %q: confidence=%f, want 0.15", ent.Name, ent.Confidence)
			}
			if ent.Tier != 4 {
				t.Errorf("heuristic %q: tier=%d, want 4", ent.Name, ent.Tier)
			}
		}
	}
}

// --- minLen 필터 검증 ---
// MeCab 서버 응답에서 1글자 토큰은 제외 (minLen=2)

func TestMinLenFilter(t *testing.T) {
	e := NewMecabExtractor("")
	// 서버 모드 doExtract: 1글자 "박"은 minLen(2)에 의해 필터, "로봇"은 통과
	// parseMeCabOutput은 동일 로직 사용
	output := `박	NNP,인명,T,박,*,*,*,*
로봇	NNG,*,T,로봇,*,*,*,*
EOS
`
	entities := e.parseMeCabOutput(output)
	for _, ent := range entities {
		if len([]rune(ent.Name)) < 2 {
			t.Errorf("1-char entity %q should be filtered by minLen", ent.Name)
		}
	}
	// 결과가 있어야 함 (최소 "로봇")
	if len(entities) == 0 {
		t.Error("expected at least one entity (로봇), got none")
	}
}
