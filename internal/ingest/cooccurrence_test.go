package ingest

import (
	"testing"
)

func TestCoOccurrenceIndex_RecordChunk(t *testing.T) {
	idx := NewCoOccurrenceIndex()

	// Record a chunk with 3 entities
	idx.RecordChunk([]string{"김유현", "SW2", "히어로즈컵"})

	// Record another chunk with overlapping entities
	idx.RecordChunk([]string{"김유현", "SW2", "앨리스"})

	// Check pair counts
	tests := []struct {
		name1, name2 string
		want          int
	}{
		{"김유현", "SW2", 2},        // appeared together in both chunks
		{"김유현", "히어로즈컵", 1},    // only first chunk
		{"김유현", "앨리스", 1},       // only second chunk
		{"SW2", "히어로즈컵", 1},      // only first chunk
		{"SW2", "앨리스", 1},         // only second chunk
		{"히어로즈컵", "앨리스", 0},    // never together
	}

	for _, tt := range tests {
		got := idx.CoOccurrenceCount(tt.name1, tt.name2)
		if got != tt.want {
			t.Errorf("CoOccurrenceCount(%q,%q) = %d, want %d", tt.name1, tt.name2, got, tt.want)
		}
	}
}

func TestCoOccurrenceIndex_AssociateOverlap(t *testing.T) {
	idx := NewCoOccurrenceIndex()

	// 김유현 appears with SW2, 히어로즈컵, 앨리스
	idx.RecordChunk([]string{"김유현", "SW2", "히어로즈컵"})
	idx.RecordChunk([]string{"김유현", "SW2", "앨리스"})

	// 도현구 appears with SW2, SLAM
	idx.RecordChunk([]string{"도현구", "SW2", "SLAM"})

	// 김유현 and 도현구 share associate "SW2"
	overlap := idx.AssociateOverlap("김유현", "도현구")
	if overlap <= 0 {
		t.Errorf("AssociateOverlap(김유현,도현구) = %.4f, want > 0 (share SW2)", overlap)
	}

	// 김유현 and 히어로즈컵 share associates SW2
	overlap2 := idx.AssociateOverlap("김유현", "히어로즈컵")
	if overlap2 <= 0 {
		t.Errorf("AssociateOverlap(김유현,히어로즈컵) = %.4f, want > 0", overlap2)
	}

	// Non-existent entity
	overlap3 := idx.AssociateOverlap("김유현", "존재안함")
	if overlap3 != 0 {
		t.Errorf("AssociateOverlap(김유현,존재안함) = %.4f, want 0", overlap3)
	}
}

func TestCoOccurrenceIndex_SingleEntity(t *testing.T) {
	idx := NewCoOccurrenceIndex()
	// Single entity — no pairs
	idx.RecordChunk([]string{"김유현"})
	pairs, entities := idx.Stats()
	if pairs != 0 {
		t.Errorf("single entity: pairs = %d, want 0", pairs)
	}
	if entities != 0 {
		t.Errorf("single entity: entities = %d, want 0", entities)
	}
}

func TestCoOccurrenceIndex_Deduplication(t *testing.T) {
	idx := NewCoOccurrenceIndex()
	// Same entity twice in one chunk — should deduplicate
	idx.RecordChunk([]string{"김유현", "김유현", "SW2"})
	// Should count as 1 pair, not 2
	if got := idx.CoOccurrenceCount("김유현", "SW2"); got != 1 {
		t.Errorf("dedup: CoOccurrenceCount = %d, want 1", got)
	}
}

func TestCoOccurrenceIndex_CaseInsensitive(t *testing.T) {
	idx := NewCoOccurrenceIndex()
	idx.RecordChunk([]string{"Alice", "BOB"})
	// Should match case-insensitively
	if got := idx.CoOccurrenceCount("alice", "bob"); got != 1 {
		t.Errorf("case-insensitive: CoOccurrenceCount = %d, want 1", got)
	}
}

func TestCoOccurrenceIndex_HasAssociates(t *testing.T) {
	idx := NewCoOccurrenceIndex()
	idx.RecordChunk([]string{"김유현", "SW2"})

	if !idx.HasAssociates("김유현") {
		t.Error("HasAssociates(김유현) = false, want true")
	}
	if !idx.HasAssociates("SW2") {
		t.Error("HasAssociates(SW2) = false, want true")
	}
	if idx.HasAssociates("없는사람") {
		t.Error("HasAssociates(없는사람) = true, want false")
	}
}
