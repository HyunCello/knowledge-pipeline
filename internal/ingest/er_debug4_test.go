package ingest

import (
	"fmt"
	"testing"
)

func TestNormalizedRegistration(t *testing.T) {
	r := NewEntityResolver()
	
	// Simulate exactly what BuildResolver does for 천영훈
	// displayName = "천영훈", aliases = ["arirang2067"]
	r.RegisterStructuredPerson("천영훈", "slack://user/U0827J85M0A", "uuid-천영훈", []string{"arirang2067"})
	
	// Also register aliases like BuildResolver does
	r.RegisterAlias("천영훈", "uuid-천영훈")
	r.RegisterAlias("arirang2067", "uuid-천영훈")
	r.RegisterAlias("U0827J85M0A", "uuid-천영훈")
	
	// Check nameIndex
	r.mu.RLock()
	fmt.Println("nameIndex entries:")
	for name, uris := range r.nameIndex {
		fmt.Printf("  %q → %v\n", name, uris)
	}
	r.mu.RUnlock()
	
	// Test resolution
	ctx := &ResolveContext{Source: "slack", References: nil}
	canonical, found, _ := r.ResolveWithContext("영훈", ctx)
	fmt.Printf("ResolveWithContext(\"영훈\") = %q, found=%v\n", canonical, found)
}
