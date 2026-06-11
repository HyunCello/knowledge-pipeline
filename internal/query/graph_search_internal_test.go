package query

import (
	"path/filepath"
	"testing"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// initTestSchema creates nodes and edges tables for testing.
func initTestSchema(t *testing.T, gs *store.DuckDBGraphStore) {
	t.Helper()

	_, err := gs.DB().Exec(`
		CREATE TABLE IF NOT EXISTS nodes (
			id           VARCHAR PRIMARY KEY,
			type         VARCHAR,
			description  VARCHAR,
			source       VARCHAR DEFAULT 'unknown',
			category     VARCHAR DEFAULT 'unstructured',
			confidence   DOUBLE DEFAULT 0.5,
			rank         INTEGER DEFAULT 0,
			created_by   VARCHAR DEFAULT 'llm_extract',
			source_uri   VARCHAR,
			valid_from   VARCHAR,
			valid_to     VARCHAR,
			provenance   JSON,
			aliases      VARCHAR[],
			merge_count  INTEGER DEFAULT 0
		)
	`)
	if err != nil {
		t.Fatalf("create nodes table: %v", err)
	}

	_, err = gs.DB().Exec(`
		CREATE TABLE IF NOT EXISTS edges (
			id                  VARCHAR PRIMARY KEY,
			source_id           VARCHAR,
			target_id           VARCHAR,
			relation            VARCHAR,
			description         VARCHAR,
			weight              DOUBLE DEFAULT 1.0,
			source              VARCHAR DEFAULT 'unknown',
			category            VARCHAR DEFAULT 'unstructured',
			confidence          DOUBLE DEFAULT 0.5,
			rank                INTEGER DEFAULT 0,
			source_uri          VARCHAR,
			created_by          VARCHAR DEFAULT 'llm_extract',
			provenance          JSON,
			valid_from          VARCHAR,
			valid_to            VARCHAR,
			conflict_resolution VARCHAR,
			competing           JSON
		)
	`)
	if err != nil {
		t.Fatalf("create edges table: %v", err)
	}
}

// newTestGraphStore creates a DuckDBGraphStore with schema for testing.
func newTestGraphStore(t *testing.T) *store.DuckDBGraphStore {
	t.Helper()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test_graph.duckdb")

	gs, err := store.NewDuckDBGraphStore(dbPath)
	if err != nil {
		t.Fatalf("open duckdb: %v", err)
	}
	t.Cleanup(func() { gs.Close() })

	initTestSchema(t, gs)
	return gs
}

// testNode creates a Node with valid defaults for DuckDB.
func testNode(id, entityType, description, source string) *model.Node {
	return &model.Node{
		NodeID:      id,
		EntityType:  entityType,
		Description: description,
		Source:      source,
		Aliases:     []string{},
		Provenance:  `{"src":"test"}`,
	}
}

// testEdge creates an Edge with valid defaults for DuckDB.
func testEdge(id, srcID, tgtID, relation string) *model.Edge {
	return &model.Edge{
		EdgeID:     id,
		SourceID:   srcID,
		TargetID:   tgtID,
		Relation:   relation,
		Provenance: `{"src":"test"}`,
	}
}

func TestGraphSearch_ByName(t *testing.T) {
	gs := newTestGraphStore(t)

	// Insert test nodes
	nodes := []*model.Node{
		testNode("robot-1", "Robot", "Autonomous cleaning robot", "test"),
		testNode("human-1", "Person", "John the engineer", "test"),
		testNode("concept-1", "Concept", "Machine learning algorithm", "test"),
	}
	for _, n := range nodes {
		_, err := gs.UpsertNode(n)
		if err != nil {
			t.Fatalf("UpsertNode(%s): %v", n.NodeID, err)
		}
	}

	results, err := GraphSearch(gs, "robot", 10)
	if err != nil {
		t.Fatalf("GraphSearch: %v", err)
	}

	// Should find "robot-1" whose description contains "robot"
	found := false
	for _, r := range results {
		if r.DocID == "robot-1" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected to find robot-1 in results, got %d results: %v", len(results), results)
	}
}

func TestGraphSearch_ByAliases(t *testing.T) {
	gs := newTestGraphStore(t)

	// Insert a node with aliases
	node := testNode("ai-1", "Technology", "Artificial intelligence system", "test")
	node.Aliases = []string{"AI", "Machine Intelligence"}
	_, err := gs.UpsertNode(node)
	if err != nil {
		t.Fatalf("UpsertNode: %v", err)
	}

	// Search by alias name — aliases are VARCHAR[] and LIKE matches on cast
	results, err := GraphSearch(gs, "Machine Intelligence", 10)
	if err != nil {
		t.Fatalf("GraphSearch: %v", err)
	}

	// The alias "Machine Intelligence" should match via aliases::VARCHAR LIKE
	found := false
	for _, r := range results {
		if r.DocID == "ai-1" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected to find ai-1 via alias match, got %d results", len(results))
	}
}

func TestGraphSearch_ByType(t *testing.T) {
	gs := newTestGraphStore(t)

	// Insert nodes with different types
	nodes := []*model.Node{
		testNode("person-1", "Person", "Alice researcher", "test"),
		testNode("person-2", "Person", "Bob developer", "test"),
		testNode("org-1", "Organization", "TechCorp", "test"),
	}
	for _, n := range nodes {
		_, err := gs.UpsertNode(n)
		if err != nil {
			t.Fatalf("UpsertNode(%s): %v", n.NodeID, err)
		}
	}

	results, err := GraphSearch(gs, "Person", 10)
	if err != nil {
		t.Fatalf("GraphSearch: %v", err)
	}

	// Should find nodes with type "Person"
	if len(results) == 0 {
		t.Error("expected results for Person type search, got 0")
	}

	personCount := 0
	for _, r := range results {
		if r.Metadata["type"] == "Person" {
			personCount++
		}
	}
	if personCount == 0 {
		t.Errorf("expected at least one Person type result, found %d Person results out of %d", personCount, len(results))
	}
}
