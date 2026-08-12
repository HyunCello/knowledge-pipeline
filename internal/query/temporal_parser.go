package query

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Package-level time variables — overridable in tests for deterministic results.
var (
	now       = time.Now().UTC()
	thisYear  = now.Year()
)

// TemporalRange represents a parsed date range [Start, End].
// Used for temporal retrieval — filtering nodes/edges by valid_from/valid_to.
type TemporalRange struct {
	Start time.Time
	End   time.Time
	// Raw is the original expression that was parsed (for debugging/logging).
	Raw string
}

// IsValid returns true if the range has been successfully parsed.
func (tr *TemporalRange) IsValid() bool {
	return !tr.Start.IsZero() && !tr.End.IsZero()
}

// IsEmpty returns true if no temporal expression was found.
func (tr *TemporalRange) IsEmpty() bool {
	return tr.Start.IsZero() && tr.End.IsZero()
}

// ParseTemporalExpression extracts a date range from a Korean/English query.
// Returns a TemporalRange and true if a temporal expression was found.
//
// Supported patterns (Korean):
//   - "작년" → last year (full year range)
//   - "올해" → this year (full year range)
//   - "재작년" → year before last
//   - "N월" or "N월달" → month N of current year (or last year if N > current month)
//   - "작년 N월" → month N of last year
//   - "YYYY년" → full year range
//   - "YYYY년 N월" → specific year+month
//   - "최근" / "요즘" → last 30 days
//   - "이번주" → this week
//   - "저번주" / "지난주" → last week
//   - "이번달" → this month
//   - "저번달" / "지난달" → last month
//   - "N일전" / "N일 전" → N days ago to now
//   - "어제" → yesterday
//   - "그저께" / "그제" → day before yesterday
//
// English (basic):
//   - "last year", "this year", "last month", "this week", "yesterday"
//   - "N days ago", "recently", "in YYYY", "in June", "last June"
//
// If no temporal expression is found, returns an empty range and false.
func ParseTemporalExpression(query string) (TemporalRange, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return TemporalRange{}, false
	}

	// Try each pattern in order — first match wins.
	// Patterns are ordered from most specific to least specific.

	// --- YYYY년 N월 (e.g., "2026년 7월") ---
	if tr, ok := parseYearMonth(q, thisYear, now); ok {
		return tr, true
	}

	// --- YYYY년 (e.g., "2026년") ---
	if tr, ok := parseYear(q, thisYear, now); ok {
		return tr, true
	}

	// --- 작년 N월 (e.g., "작년 7월") ---
	if tr, ok := parseLastYearMonth(q, thisYear, now); ok {
		return tr, true
	}

	// --- 재작년 (e.g., "재작년") ---
	if tr, ok := parseYearBeforeLast(q, thisYear, now); ok {
		return tr, true
	}

	// --- 작년 ---
	if tr, ok := parseLastYear(q, thisYear, now); ok {
		return tr, true
	}

	// --- 올해 ---
	if tr, ok := parseThisYear(q, thisYear, now); ok {
		return tr, true
	}

	// --- N월 / N월달 (e.g., "7월", "12월달") ---
	if tr, ok := parseMonth(q, thisYear, now); ok {
		return tr, true
	}

	// --- 이번달 / 저번달 / 지난달 ---
	if tr, ok := parseRelativeMonth(q, now); ok {
		return tr, true
	}

	// --- 이번주 / 저번주 / 지난주 ---
	if tr, ok := parseRelativeWeek(q, now); ok {
		return tr, true
	}

	// --- 최근 / 요즘 ---
	if tr, ok := parseRecent(q, now); ok {
		return tr, true
	}

	// --- N일전 / N일 전 ---
	if tr, ok := parseDaysAgo(q, now); ok {
		return tr, true
	}

	// --- 어제 / 그저께 / 그제 ---
	if tr, ok := parseYesterday(q, now); ok {
		return tr, true
	}

	// --- English patterns ---
	if tr, ok := parseEnglishTemporal(q, thisYear, now); ok {
		return tr, true
	}

	return TemporalRange{Raw: q}, false
}

// --- Korean parsers ---

var reYearMonth = regexp.MustCompile(`(\d{4})\s*년\s*(\d{1,2})\s*월`)

func parseYearMonth(q string, _ int, _ time.Time) (TemporalRange, bool) {
	m := reYearMonth.FindStringSubmatch(q)
	if m == nil {
		return TemporalRange{}, false
	}
	year, _ := strconv.Atoi(m[1])
	month, _ := strconv.Atoi(m[2])
	if month < 1 || month > 12 {
		return TemporalRange{}, false
	}
	start := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, 0).Add(-time.Second)
	return TemporalRange{Start: start, End: end, Raw: m[0]}, true
}

var reYearOnly = regexp.MustCompile(`(\d{4})\s*년`)

func parseYear(q string, _ int, _ time.Time) (TemporalRange, bool) {
	m := reYearOnly.FindStringSubmatch(q)
	if m == nil {
		return TemporalRange{}, false
	}
	year, _ := strconv.Atoi(m[1])
	start := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(year, 12, 31, 23, 59, 59, 0, time.UTC)
	return TemporalRange{Start: start, End: end, Raw: m[0]}, true
}

var reLastYearMonth = regexp.MustCompile(`작년\s*(\d{1,2})\s*월`)

func parseLastYearMonth(q string, thisYear int, _ time.Time) (TemporalRange, bool) {
	m := reLastYearMonth.FindStringSubmatch(q)
	if m == nil {
		return TemporalRange{}, false
	}
	month, _ := strconv.Atoi(m[1])
	if month < 1 || month > 12 {
		return TemporalRange{}, false
	}
	year := thisYear - 1
	start := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, 0).Add(-time.Second)
	return TemporalRange{Start: start, End: end, Raw: m[0]}, true
}

func parseYearBeforeLast(q string, thisYear int, _ time.Time) (TemporalRange, bool) {
	if !strings.Contains(q, "재작년") {
		return TemporalRange{}, false
	}
	year := thisYear - 2
	start := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(year, 12, 31, 23, 59, 59, 0, time.UTC)
	return TemporalRange{Start: start, End: end, Raw: "재작년"}, true
}

func parseLastYear(q string, thisYear int, _ time.Time) (TemporalRange, bool) {
	if !strings.Contains(q, "작년") {
		return TemporalRange{}, false
	}
	year := thisYear - 1
	start := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(year, 12, 31, 23, 59, 59, 0, time.UTC)
	return TemporalRange{Start: start, End: end, Raw: "작년"}, true
}

func parseThisYear(q string, thisYear int, _ time.Time) (TemporalRange, bool) {
	if !strings.Contains(q, "올해") && !strings.Contains(q, "금년") {
		return TemporalRange{}, false
	}
	start := time.Date(thisYear, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(thisYear, 12, 31, 23, 59, 59, 0, time.UTC)
	return TemporalRange{Start: start, End: end, Raw: "올해"}, true
}

var reMonthOnly = regexp.MustCompile(`(\d{1,2})\s*월(?:달)?`)

func parseMonth(q string, thisYear int, now time.Time) (TemporalRange, bool) {
	// Don't match if preceded by a year (handled by parseYearMonth/parseLastYearMonth)
	// Check all N월 matches and find one that's NOT part of a year+month pattern
	matches := reMonthOnly.FindAllStringSubmatch(q, -1)
	if len(matches) == 0 {
		return TemporalRange{}, false
	}
	// If the query contains a year+month pattern, skip — those are handled elsewhere
	if reYearMonth.MatchString(q) || reLastYearMonth.MatchString(q) {
		return TemporalRange{}, false
	}
	// Take the first match
	m := matches[0]
	month, _ := strconv.Atoi(m[1])
	if month < 1 || month > 12 {
		return TemporalRange{}, false
	}
	// If the month is in the future (month > current month), use last year
	year := thisYear
	if time.Month(month) > now.Month() {
		year = thisYear - 1
	}
	start := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, 0).Add(-time.Second)
	return TemporalRange{Start: start, End: end, Raw: m[0]}, true
}

func parseRelativeMonth(q string, now time.Time) (TemporalRange, bool) {
	if strings.Contains(q, "이번달") {
		start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		end := start.AddDate(0, 1, 0).Add(-time.Second)
		return TemporalRange{Start: start, End: end, Raw: "이번달"}, true
	}
	if strings.Contains(q, "저번달") || strings.Contains(q, "지난달") {
		lastMonth := now.AddDate(0, -1, 0)
		start := time.Date(lastMonth.Year(), lastMonth.Month(), 1, 0, 0, 0, 0, time.UTC)
		end := start.AddDate(0, 1, 0).Add(-time.Second)
		return TemporalRange{Start: start, End: end, Raw: "저번달"}, true
	}
	return TemporalRange{}, false
}

func parseRelativeWeek(q string, now time.Time) (TemporalRange, bool) {
	if strings.Contains(q, "이번주") {
		// Week starts on Monday
		weekday := int(now.Weekday())
		if weekday == 0 {
			weekday = 7 // Sunday = 7
		}
		start := now.AddDate(0, 0, -(weekday - 1)).Truncate(24 * time.Hour)
		end := start.AddDate(0, 0, 7).Add(-time.Second)
		return TemporalRange{Start: start, End: end, Raw: "이번주"}, true
	}
	if strings.Contains(q, "저번주") || strings.Contains(q, "지난주") {
		weekday := int(now.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		thisWeekStart := now.AddDate(0, 0, -(weekday - 1)).Truncate(24 * time.Hour)
		start := thisWeekStart.AddDate(0, 0, -7)
		end := thisWeekStart.Add(-time.Second)
		return TemporalRange{Start: start, End: end, Raw: "저번주"}, true
	}
	return TemporalRange{}, false
}

func parseRecent(q string, now time.Time) (TemporalRange, bool) {
	if strings.Contains(q, "최근") || strings.Contains(q, "요즘") || strings.Contains(q, "최근에") {
		end := now
		start := now.AddDate(0, 0, -30) // last 30 days
		return TemporalRange{Start: start, End: end, Raw: "최근"}, true
	}
	return TemporalRange{}, false
}

var reDaysAgo = regexp.MustCompile(`(\d+)\s*일\s*전`)

func parseDaysAgo(q string, now time.Time) (TemporalRange, bool) {
	m := reDaysAgo.FindStringSubmatch(q)
	if m == nil {
		return TemporalRange{}, false
	}
	days, _ := strconv.Atoi(m[1])
	start := now.AddDate(0, 0, -days)
	return TemporalRange{Start: start, End: now, Raw: m[0]}, true
}

func parseYesterday(q string, now time.Time) (TemporalRange, bool) {
	if strings.Contains(q, "어제") {
		yesterday := now.AddDate(0, 0, -1)
		start := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 0, 0, 0, 0, time.UTC)
		end := start.Add(24*time.Hour - time.Second)
		return TemporalRange{Start: start, End: end, Raw: "어제"}, true
	}
	if strings.Contains(q, "그저께") || strings.Contains(q, "그제") {
		day := now.AddDate(0, 0, -2)
		start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
		end := start.Add(24*time.Hour - time.Second)
		return TemporalRange{Start: start, End: end, Raw: "그저께"}, true
	}
	return TemporalRange{}, false
}

// --- English parsers (basic) ---

var reEnglishYear = regexp.MustCompile(`\bin\s+(\d{4})\b`)

func parseEnglishTemporal(q string, thisYear int, now time.Time) (TemporalRange, bool) {
	// "in 2026"
	if m := reEnglishYear.FindStringSubmatch(q); m != nil {
		year, _ := strconv.Atoi(m[1])
		start := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
		end := time.Date(year, 12, 31, 23, 59, 59, 0, time.UTC)
		return TemporalRange{Start: start, End: end, Raw: m[0]}, true
	}

	// "last year"
	if strings.Contains(q, "last year") {
		year := thisYear - 1
		start := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
		end := time.Date(year, 12, 31, 23, 59, 59, 0, time.UTC)
		return TemporalRange{Start: start, End: end, Raw: "last year"}, true
	}

	// "this year"
	if strings.Contains(q, "this year") {
		start := time.Date(thisYear, 1, 1, 0, 0, 0, 0, time.UTC)
		end := time.Date(thisYear, 12, 31, 23, 59, 59, 0, time.UTC)
		return TemporalRange{Start: start, End: end, Raw: "this year"}, true
	}

	// "last month"
	if strings.Contains(q, "last month") {
		lastMonth := now.AddDate(0, -1, 0)
		start := time.Date(lastMonth.Year(), lastMonth.Month(), 1, 0, 0, 0, 0, time.UTC)
		end := start.AddDate(0, 1, 0).Add(-time.Second)
		return TemporalRange{Start: start, End: end, Raw: "last month"}, true
	}

	// "this week"
	if strings.Contains(q, "this week") {
		weekday := int(now.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		start := now.AddDate(0, 0, -(weekday - 1)).Truncate(24 * time.Hour)
		end := start.AddDate(0, 7, 0).Add(-time.Second)
		return TemporalRange{Start: start, End: end, Raw: "this week"}, true
	}

	// "yesterday"
	if strings.Contains(q, "yesterday") {
		yesterday := now.AddDate(0, 0, -1)
		start := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 0, 0, 0, 0, time.UTC)
		end := start.Add(24*time.Hour - time.Second)
		return TemporalRange{Start: start, End: end, Raw: "yesterday"}, true
	}

	// "recently"
	if strings.Contains(q, "recently") {
		end := now
		start := now.AddDate(0, 0, -30)
		return TemporalRange{Start: start, End: end, Raw: "recently"}, true
	}

	// "N days ago"
	if m := regexp.MustCompile(`(\d+)\s*days\s*ago`).FindStringSubmatch(q); m != nil {
		days, _ := strconv.Atoi(m[1])
		start := now.AddDate(0, 0, -days)
		return TemporalRange{Start: start, End: now, Raw: m[0]}, true
	}

	// English month names: "in January", "last June", etc.
	monthNames := map[string]time.Month{
		"january": time.January, "february": time.February, "march": time.March,
		"april": time.April, "may": time.May, "june": time.June,
		"july": time.July, "august": time.August, "september": time.September,
		"october": time.October, "november": time.November, "december": time.December,
	}
	for name, month := range monthNames {
		if strings.Contains(q, "in "+name) || strings.Contains(q, "last "+name) {
			year := thisYear
			if strings.Contains(q, "last "+name) {
				year = thisYear - 1
			} else if month > now.Month() {
				year = thisYear - 1
			}
			start := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
			end := start.AddDate(0, 1, 0).Add(-time.Second)
			return TemporalRange{Start: start, End: end, Raw: name}, true
		}
	}

	return TemporalRange{}, false
}

// FormatDateRange returns a human-readable string for logging/debugging.
func (tr *TemporalRange) FormatDateRange() string {
	if tr.IsEmpty() {
		return "(no temporal expression)"
	}
	return tr.Start.Format("2006-01-02") + " ~ " + tr.End.Format("2006-01-02")
}
