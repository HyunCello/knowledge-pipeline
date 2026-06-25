package ingest

import (
	"fmt"
	"testing"
)

func TestNormalizedInNameIndex(t *testing.T) {
	r := NewEntityResolver()
	
	// Register with displayName "천영훈" and aliases ["영훈"]
	r.RegisterStructuredPerson("천영훈", "slack://user/U0827J85M0A", "uuid-천영훈", []string{"영훈"})
	
	// Check if "영훈" (normalized from "천영훈") is in nameIndex
	// It should be there from both: alias registration AND normalized form registration
	r.mu.RLock()
	uris, ok := r.nameIndex["영훈"]
	fmt.Printf("nameIndex[\"영훈\"] = %v (exists=%v)\n", uris, ok)
	
	// Also check normalized form
	uris2, ok2 := r.nameIndex["유현"]
	fmt.Printf("nameIndex[\"유현\"] = %v (exists=%v) — should NOT exist (not registered)\n", uris2, ok2)
	r.mu.RUnlock()
	
	// Now register 김유현 with alias "유현"
	r.RegisterStructuredPerson("김유현", "slack://user/U081FQT6ZB5", "uuid-김유현", []string{"yuhyunkim", "유현"})
	
	r.mu.RLock()
	uris3, ok3 := r.nameIndex["유현"]
	fmt.Printf("After register 김유현: nameIndex[\"유현\"] = %v (exists=%v)\n", uris3, ok3)
	r.mu.RUnlock()
}
