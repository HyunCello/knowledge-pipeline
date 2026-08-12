package query

import (
	"testing"
	"time"
)

func TestParseTemporalExpression(t *testing.T) {
	// Fix "now" to 2026-08-11 for deterministic tests
	now = time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	thisYear = 2026

	tests := []struct {
		name      string
		query     string
		wantFound bool
		wantStart string // YYYY-MM-DD
		wantEnd   string // YYYY-MM-DD
	}{
		// Korean
		{"작년", "작년에 무엇을 했나요?", true, "2025-01-01", "2025-12-31"},
		{"올해", "올해 계획은?", true, "2026-01-01", "2026-12-31"},
		{"재작년", "재작년 프로젝트", true, "2024-01-01", "2024-12-31"},
		{"7월", "7월에 있었던 일", true, "2026-07-01", "2026-07-31"},
		{"작년 7월", "작년 7월 회의", true, "2025-07-01", "2025-07-31"},
		{"2026년", "2026년 히어로즈컵", true, "2026-01-01", "2026-12-31"},
		{"2026년 7월", "2026년 7월 준비", true, "2026-07-01", "2026-07-31"},
		{"최근", "최근 변경된 거", true, "2026-07-12", "2026-08-11"},
		{"이번달", "이번달 작업", true, "2026-08-01", "2026-08-31"},
		{"저번달", "저번달 리뷰", true, "2026-07-01", "2026-07-31"},
		{"이번주", "이번주 일정", true, "2026-08-10", "2026-08-16"},
		{"지난주", "지난주 이슈", true, "2026-08-03", "2026-08-09"},
		{"3일전", "3일전 커밋", true, "2026-08-08", "2026-08-11"},
		{"어제", "어제 한 일", true, "2026-08-10", "2026-08-10"},

		// English
		{"last year", "what happened last year?", true, "2025-01-01", "2025-12-31"},
		{"this year", "this year plan", true, "2026-01-01", "2026-12-31"},
		{"in 2025", "in 2025 we did", true, "2025-01-01", "2025-12-31"},
		{"last month", "last month review", true, "2026-07-01", "2026-07-31"},
		{"yesterday", "yesterday commit", true, "2026-08-10", "2026-08-10"},
		{"recently", "recently changed", true, "2026-07-12", "2026-08-11"},
		{"5 days ago", "5 days ago deploy", true, "2026-08-06", "2026-08-11"},
		{"last June", "last June meeting", true, "2025-06-01", "2025-06-30"},
		{"in June", "in June event", true, "2026-06-01", "2026-06-30"}, // June < August, so this year

		// No temporal
		{"no temporal", "SW2 팀은 뭐해?", false, "", ""},
		{"no temporal 2", "히어로즈컵 준비 상황?", false, "", ""},
		{"no temporal 3", "김유현 역할은?", false, "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, found := ParseTemporalExpression(tt.query)
			if found != tt.wantFound {
				t.Errorf("found = %v, want %v (query: %q)", found, tt.wantFound, tt.query)
				return
			}
			if !tt.wantFound {
				return
			}
			if !tr.IsValid() {
				t.Errorf("range not valid for %q: %+v", tt.query, tr)
				return
			}
			gotStart := tr.Start.Format("2006-01-02")
			gotEnd := tr.End.Format("2006-01-02")
			if gotStart != tt.wantStart {
				t.Errorf("start = %s, want %s (query: %q)", gotStart, tt.wantStart, tt.query)
			}
			if gotEnd != tt.wantEnd {
				t.Errorf("end = %s, want %s (query: %q)", gotEnd, tt.wantEnd, tt.query)
			}
		})
	}
}

func TestHasTemporalExpression(t *testing.T) {
	tests := []struct {
		query string
		want  bool
	}{
		{"작년에 무엇을 했나요?", true},
		{"7월 회의", true},
		{"최근 변경사항", true},
		{"SW2 팀은 뭐해?", false},
		{"히어로즈컵 준비", false},
		{"last year summary", true},
		{"yesterday deploy", true},
	}
	for _, tt := range tests {
		got := HasTemporalExpression(tt.query)
		if got != tt.want {
			t.Errorf("HasTemporalExpression(%q) = %v, want %v", tt.query, got, tt.want)
		}
	}
}
