package ingest

import (
	"fmt"
	"testing"
)

func TestNameIndexContents(t *testing.T) {
	r := NewEntityResolver()
	
	// Simulate what BuildResolver does
	r.RegisterStructuredPerson("천영훈", "slack://user/U0827J85M0A", "uuid-천영훈", []string{"영훈"})
	r.RegisterStructuredPerson("강기훈", "slack://user/U082WC6FZA4", "uuid-강기훈", []string{"gh.kang", "기훈"})
	r.RegisterStructuredPerson("김유현", "slack://user/U081FQT6ZB5", "uuid-김유현", []string{"yuhyunkim", "유현"})
	
	// Also register aliases (like BuildResolver does after RegisterStructuredPerson)
	r.RegisterAlias("천영훈", "uuid-천영훈")
	r.RegisterAlias("영훈", "uuid-천영훈")
	r.RegisterAlias("U0827J85M0A", "uuid-천영훈")
	
	fmt.Printf("nameIndex count: %d\n", r.NameIndexCount())
	fmt.Printf("uriIndex count: %d\n", r.URICount())
	
	// Check what's in nameIndex
	r.mu.RLock()
	for name, uris := range r.nameIndex {
		fmt.Printf("  nameIndex[%q] = %v\n", name, uris)
	}
	r.mu.RUnlock()
	
	// Now test resolution
	testCases := []string{"천영훈", "영훈", "영훈씨", "강기훈", "기훈", "기훈이형", "김유현", "유현", "유현쌤"}
	ctx := &ResolveContext{Source: "slack", References: nil}
	
	for _, tc := range testCases {
		canonical, found, assurance := r.ResolveWithContext(tc, ctx)
		status := "❌"
		if found {
			status = "✅"
		}
		fmt.Printf("  %-10s → %-20s found=%v assurance=%d %s\n", tc, canonical, found, assurance, status)
	}
}
