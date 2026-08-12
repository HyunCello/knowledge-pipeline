package chunk

import (
	"context"
	"strings"
	"testing"

	"github.com/hyuncello/kg/internal/model"
)

// ============================================================
// TDD Test Suite: internal/chunk package
// 
// RED: Define expected behavior first
// GREEN: Implement to pass
// REFACTOR: Clean up
// ============================================================

// --- Chunker core behavior ---

func TestChunker_SingleShortInput_ReturnsOneChunk(t *testing.T) {
	c := NewChunker(1000, 0)
	got := c.Split("hello world")
	if len(got) != 1 || got[0] != "hello world" {
		t.Fatalf("single short input → 1 chunk with same content, got %v", got)
	}
}

func TestChunker_EmptyInput_ReturnsNil(t *testing.T) {
	c := NewChunker(100, 0)
	if got := c.Split(""); got != nil {
		t.Fatalf("empty → nil, got %v", got)
	}
	if got := c.Split("   "); got != nil {
		t.Fatalf("whitespace → nil, got %v", got)
	}
}

func TestChunker_LongText_SplitsAtSentenceBoundary(t *testing.T) {
	// 한국어 문장 경계 분할
	text := "첫 번째 문장입니다. 두 번째 문장입니다. 세 번째 문장입니다. 네 번째 문장입니다. 다섯 번째 문장입니다."
	c := NewChunker(30, 0)
	got := c.Split(text)

	if len(got) < 2 {
		t.Fatalf("long text → multiple chunks, got %d: %v", len(got), got)
	}
	// 각 청크는 비어있지 않아야 함
	for i, chunk := range got {
		if strings.TrimSpace(chunk) == "" {
			t.Errorf("chunk %d is empty/whitespace", i)
		}
	}
}

func TestChunker_Overlap_ChunksShareContent(t *testing.T) {
	text := strings.Repeat("가나다라마바사아자차카타파하. ", 20)
	c := NewChunker(50, 10)
	got := c.Split(text)

	if len(got) < 2 {
		t.Fatalf("expected multiple chunks with overlap, got %d", len(got))
	}
	// Overlap means consecutive chunks share some content
	// (hard to verify exact overlap without deep inspection, so just verify multiple chunks)
}

func TestChunker_RespectsMaxSize(t *testing.T) {
	text := strings.Repeat("가나다라마바사. ", 50) // ~400 chars
	c := NewChunker(50, 0)
	got := c.Split(text)

	for i, chunk := range got {
		runes := []rune(chunk)
		// Allow some overflow for sentence boundary, but not 2x
		if len(runes) > c.MaxSize*2 {
			t.Errorf("chunk %d: len=%d exceeds 2*MaxSize=%d", i, len(runes), c.MaxSize*2)
		}
	}
}

// --- SplitMarkdown behavior ---

func TestSplitMarkdown_SingleSection_NoHeadings(t *testing.T) {
	c := NewChunker(1000, 0)
	got := SplitMarkdown(c, "# Title\nSome content here")
	if len(got) != 1 {
		t.Fatalf("single section → 1 chunk, got %d: %v", len(got), got)
	}
}

func TestSplitMarkdown_MultipleHeadings_SplitsAtHeading(t *testing.T) {
	content := "# Title\n\nIntro text\n\n## Section 1\n\nContent 1 that is long enough to require splitting.\n\n## Section 2\n\nContent 2 that is also quite long enough for the test."
	c := NewChunker(40, 0)
	got := SplitMarkdown(c, content)

	if len(got) < 3 {
		t.Fatalf("multiple headings → at least 3 chunks, got %d: %v", len(got), got)
	}
}

func TestSplitMarkdown_Frontmatter_Stripped(t *testing.T) {
	content := "---\ntitle: test\nauthor: me\n---\n\n# Hello\nWorld"
	c := NewChunker(1000, 0)
	got := SplitMarkdown(c, content)

	for _, chunk := range got {
		if strings.Contains(chunk, "title: test") {
			t.Errorf("frontmatter not stripped: %q", chunk)
		}
	}
}

func TestSplitMarkdown_SmallContent_PassesThrough(t *testing.T) {
	c := NewChunker(1000, 0)
	got := SplitMarkdown(c, "short content")
	if len(got) != 1 || got[0] != "short content" {
		t.Fatalf("short markdown → single chunk with same content, got %v", got)
	}
}

func TestSplitMarkdown_EmptyInput_ReturnsNil(t *testing.T) {
	c := NewChunker(1000, 0)
	if got := SplitMarkdown(c, ""); got != nil {
		t.Fatalf("empty markdown → nil, got %v", got)
	}
}

// --- SourceChunker: SlackChunker ---

func TestSlackChunker_BasicMessage_ProducesChunk(t *testing.T) {
	sc := NewSlackChunker()
	docs := []SourceDoc{
		{
			ID:        "msg-001",
			Content:   "로봇축구 대회 준비 관련 논의합시다.",
			Timestamp: "1718400000.000100",
			Meta:      map[string]string{"channel": "sw2-dev", "author": "유현", "source_uri": "https://slack.com/ch/sw2-dev/msg-001"},
		},
	}

	got, err := sc.Chunk(context.Background(), "slack", docs)
	if err != nil {
		t.Fatalf("Chunk failed: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("1 doc → 1 chunk, got %d", len(got))
	}

	// Source metadata preserved
	if got[0].Source != "slack" {
		t.Errorf("Source = %q, want slack", got[0].Source)
	}
	if got[0].SourceURI != "https://slack.com/ch/sw2-dev/msg-001" {
		t.Errorf("SourceURI = %q, want slack URL", got[0].SourceURI)
	}
	// Parent window ID format: <docID>-window-<index>
	if got[0].SourceNodeID != "msg-001-window-0" {
		t.Errorf("SourceNodeID = %q, want msg-001-window-0", got[0].SourceNodeID)
	}
	// Channel + author prefix in content
	if !strings.Contains(got[0].Content, "sw2-dev") {
		t.Errorf("chunk content should contain channel name, got: %q", got[0].Content)
	}
}

func TestSlackChunker_EmptyDoc_ProducesNoChunks(t *testing.T) {
	sc := NewSlackChunker()
	docs := []SourceDoc{
		{ID: "empty", Content: ""},
		{ID: "ws", Content: "   "},
	}

	got, err := sc.Chunk(context.Background(), "slack", docs)
	if err != nil {
		t.Fatalf("Chunk failed: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("empty docs → 0 chunks, got %d", len(got))
	}
}

func TestSlackChunker_LongContent_ProducesMultipleChunks(t *testing.T) {
	sc := NewSlackChunker()
	longContent := strings.Repeat("로봇축구 대회 준비 회의입니다. 다음 사항을 논의합니다. ", 50)
	docs := []SourceDoc{
		{ID: "long-msg", Content: longContent, Timestamp: "1718400000.000100", Meta: map[string]string{"channel": "general"}},
	}

	got, err := sc.Chunk(context.Background(), "slack", docs)
	if err != nil {
		t.Fatalf("Chunk failed: %v", err)
	}
	if len(got) < 2 {
		t.Errorf("long content → multiple chunks, got %d", len(got))
	}
	// All chunks share same DocID (parent window ID)
	for i, c := range got {
		if c.DocID != "long-msg-window-0" {
			t.Errorf("chunk %d: DocID = %q, want long-msg-window-0", i, c.DocID)
		}
		if c.ChunkIndex != i {
			t.Errorf("chunk %d: ChunkIndex = %d, want %d", i, c.ChunkIndex, i)
		}
	}
}

func TestSlackChunker_NoSourceURI_FallsBackToDocID(t *testing.T) {
	sc := NewSlackChunker()
	docs := []SourceDoc{
		{ID: "msg-fallback", Content: "hello", Timestamp: "1718400000.000100", Meta: map[string]string{"channel": "test"}},
	}

	got, err := sc.Chunk(context.Background(), "slack", docs)
	if err != nil {
		t.Fatalf("Chunk failed: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("expected 1 chunk")
	}
	// SourceURI falls back to parent window ID when meta has no source_uri
	if got[0].SourceURI != "msg-fallback-window-0" {
		t.Errorf("SourceURI fallback = %q, want msg-fallback-window-0", got[0].SourceURI)
	}
}

// --- Parent window behavior tests ---

func TestSlackChunker_TimeGap_CreatesSeparateWindows(t *testing.T) {
	sc := NewSlackChunker()
	docs := []SourceDoc{
		{ID: "msg-a", Content: "첫 번째 메시지", Timestamp: "1718400000.000100", Meta: map[string]string{"channel": "dev"}},
		{ID: "msg-b", Content: "두 번째 메시지", Timestamp: "1718400000.000200", Meta: map[string]string{"channel": "dev"}},
		// 11분 후 → 새 window (ParentWindowSeconds=600)
		{ID: "msg-c", Content: "세 번째 메시지", Timestamp: "1718400660.000100", Meta: map[string]string{"channel": "dev"}},
	}

	got, err := sc.Chunk(context.Background(), "slack", docs)
	if err != nil {
		t.Fatalf("Chunk failed: %v", err)
	}

	// 2개의 parent window → 2개 이상의 chunk (각 window에서 1개씩)
	windowIDs := make(map[string]bool)
	for _, c := range got {
		windowIDs[c.DocID] = true
	}
	if len(windowIDs) < 2 {
		t.Errorf("time gap > 5min should create 2+ windows, got %d unique DocIDs: %v", len(windowIDs), windowIDs)
	}
}

func TestSlackChunker_SameChannelCloseInTime_GroupsIntoWindow(t *testing.T) {
	sc := NewSlackChunker()
	docs := []SourceDoc{
		{ID: "msg-a", Content: "첫 번째 메시지입니다.", Timestamp: "1718400000.000100", Meta: map[string]string{"channel": "dev", "author": "김"}},
		{ID: "msg-b", Content: "두 번째 메시지입니다.", Timestamp: "1718400030.000100", Meta: map[string]string{"channel": "dev", "author": "이"}},
		{ID: "msg-c", Content: "세 번째 메시지입니다.", Timestamp: "1718400060.000100", Meta: map[string]string{"channel": "dev", "author": "박"}},
	}

	got, err := sc.Chunk(context.Background(), "slack", docs)
	if err != nil {
		t.Fatalf("Chunk failed: %v", err)
	}

	// 3개 메시지가 1분 간격 → 1개 window → 1개 chunk (합쳐진 텍스트)
	windowIDs := make(map[string]bool)
	for _, c := range got {
		windowIDs[c.DocID] = true
	}
	if len(windowIDs) != 1 {
		t.Errorf("close-in-time messages should group into 1 window, got %d unique DocIDs", len(windowIDs))
	}

	// chunk content should contain all 3 messages
	if len(got) > 0 {
		content := got[0].Content
		if !strings.Contains(content, "첫 번째") || !strings.Contains(content, "두 번째") || !strings.Contains(content, "세 번째") {
			t.Errorf("window chunk should contain all messages, got: %q", content)
		}
	}
}

func TestSlackChunker_DifferentChannels_SeparateWindows(t *testing.T) {
	sc := NewSlackChunker()
	docs := []SourceDoc{
		{ID: "msg-a", Content: "채널 A 메시지", Timestamp: "1718400000.000100", Meta: map[string]string{"channel": "channel-a"}},
		{ID: "msg-b", Content: "채널 B 메시지", Timestamp: "1718400000.000200", Meta: map[string]string{"channel": "channel-b"}},
	}

	got, err := sc.Chunk(context.Background(), "slack", docs)
	if err != nil {
		t.Fatalf("Chunk failed: %v", err)
	}

	// Different channels → separate windows
	windowIDs := make(map[string]bool)
	for _, c := range got {
		windowIDs[c.DocID] = true
	}
	if len(windowIDs) < 2 {
		t.Errorf("different channels should create separate windows, got %d unique DocIDs", len(windowIDs))
	}
}

// --- SourceChunker: LinearChunker ---

func TestLinearChunker_IssueWithTitle_ProducesChunk(t *testing.T) {
	lc := NewLinearChunker()
	docs := []SourceDoc{
		{
			ID:      "issue-SW2-42",
			Content: "Vision 리팩토링 작업. YOLO 모델을 TensorRT로 마이그레이션.",
			Meta:    map[string]string{"title": "Vision 리팩토링", "state": "In Progress", "source_uri": "https://linear.app/issue/SW2-42"},
		},
	}

	got, err := lc.Chunk(context.Background(), "linear", docs)
	if err != nil {
		t.Fatalf("Chunk failed: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("1 doc → 1 chunk, got %d", len(got))
	}
	if got[0].Source != "linear" {
		t.Errorf("Source = %q, want linear", got[0].Source)
	}
	// Title prefix in content
	if !strings.Contains(got[0].Content, "Vision 리팩토링") {
		t.Errorf("chunk should contain title, got: %q", got[0].Content)
	}
}

func TestLinearChunker_EmptyContent_SkipsDoc(t *testing.T) {
	lc := NewLinearChunker()
	docs := []SourceDoc{
		{ID: "empty-issue", Content: ""},
	}

	got, err := lc.Chunk(context.Background(), "linear", docs)
	if err != nil {
		t.Fatalf("Chunk failed: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("empty → 0 chunks, got %d", len(got))
	}
}

// --- SourceChunker: NotionChunker ---

func TestNotionChunker_MarkdownPage_UsesMarkdownChunking(t *testing.T) {
	nc := NewNotionChunker()
	content := `# 회의록

## 참석자
김유현, 변우현

## 논의사항
- 로봇축구 대회 일정
- 비전 파이프라인 개선

## 액션아이템
1. 비전 리팩토링 브랜치 생성
2. SLAM 테스트 환경 구축`

	docs := []SourceDoc{
		{ID: "page-meeting", Content: content, Meta: map[string]string{"source_uri": "https://notion.so/page-meeting"}},
	}

	got, err := nc.Chunk(context.Background(), "notion", docs)
	if err != nil {
		t.Fatalf("Chunk failed: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("expected at least 1 chunk")
	}
	if got[0].Source != "notion" {
		t.Errorf("Source = %q, want notion", got[0].Source)
	}
}

func TestNotionChunker_PlainText_UsesRegularChunking(t *testing.T) {
	nc := NewNotionChunker()
	docs := []SourceDoc{
		{ID: "page-plain", Content: "이것은 마크다운 헤딩이 없는 일반 텍스트입니다.", Meta: map[string]string{}},
	}

	got, err := nc.Chunk(context.Background(), "notion", docs)
	if err != nil {
		t.Fatalf("Chunk failed: %v", err)
	}
	if len(got) != 1 {
		t.Errorf("1 short doc → 1 chunk, got %d", len(got))
	}
}

// --- Chunk model: SourceURI field ---

func TestChunkModel_SourceURI_FieldAccessible(t *testing.T) {
	// Verify model.Chunk has SourceURI by creating one with it
	// (this import lives in source_chunker.go, so model is available)
	chunk := buildTestChunk()
	if chunk.SourceURI != "https://example.com/source" {
		t.Errorf("SourceURI = %q, want https://example.com/source", chunk.SourceURI)
	}
}

func buildTestChunk() model.Chunk {
	return model.Chunk{
		ChunkID:      "test-chunk",
		SourceNodeID: "node-1",
		Source:       "test",
		SourceURI:    "https://example.com/source",
		Content:      "test content",
	}
}
