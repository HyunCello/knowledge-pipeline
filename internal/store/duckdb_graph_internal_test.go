package store

import (
	"path/filepath"
	"testing"

	"github.com/hyuncello/kg/internal/model"
)

// initGraphSchema creates the nodes and edges tables in the DuckDB database.
// The column order must match the INSERT statements in duckdb_graph.go.
func initGraphSchema(t *testing.T, store *DuckDBGraphStore) {
	t.Helper()

	_, err := store.DB().Exec(`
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

	// Column order matches the INSERT in duckdb_graph.go:
	// id, source_id, target_id, relation, description, weight, source, category, confidence, rank,
	// source_uri, created_by, provenance, valid_from, valid_to, conflict_resolution, competing
	_, err = store.DB().Exec(`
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

func newTestGraphStore(t *testing.T) *DuckDBGraphStore {
	t.Helper()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test_graph.duckdb")

	store, err := NewDuckDBGraphStore(dbPath)
	if err != nil {
		t.Fatalf("open duckdb: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	initGraphSchema(t, store)
	return store
}

// testNode creates a Node with valid defaults for DuckDB JSON/VARCHAR[] columns.
func testNode(id, entityType, description, source string) *model.Node {
	return &model.Node{
		NodeID:      id,
		EntityType:  entityType,
		Description: description,
		Source:      source,
		Aliases:     []string{},    // non-nil to avoid "null" JSON marshaling
		Provenance:  `{"src":"test"}`, // valid JSON for JSON column
	}
}

// testEdge creates an Edge with valid defaults for DuckDB JSON column.
func testEdge(id, srcID, tgtID, relation string) *model.Edge {
	return &model.Edge{
		EdgeID:     id,
		SourceID:   srcID,
		TargetID:   tgtID,
		Relation:   relation,
		Provenance: `{"src":"test"}`, // valid JSON for JSON column
	}
}

func TestDuckDBGraphStore_CreateAndGetNode(t *testing.T) {
	store := newTestGraphStore(t)

	node := testNode("node-1", "Person", "Test person", "test")
	node.Category = "structured"
	node.Confidence = 0.9
	node.Rank = "preferred"
	node.CreatedBy = "tester"
	node.SourceURI = "https://example.com"
	node.Aliases = []string{"Alice", "A"}
	node.MergeCount = 1

	created, err := store.UpsertNode(node)
	if err != nil {
		t.Fatalf("UpsertNode: %v", err)
	}
	if !created {
		t.Error("expected created=true for new node")
	}

	got, err := store.GetNode("node-1")
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}

	if got.NodeID != "node-1" {
		t.Errorf("NodeID = %q, want %q", got.NodeID, "node-1")
	}
	if got.EntityType != "Person" {
		t.Errorf("EntityType = %q, want %q", got.EntityType, "Person")
	}
	if got.Description != "Test person" {
		t.Errorf("Description = %q, want %q", got.Description, "Test person")
	}
	if got.Source != "test" {
		t.Errorf("Source = %q, want %q", got.Source, "test")
	}
	if got.Confidence != 0.9 {
		t.Errorf("Confidence = %f, want %f", got.Confidence, 0.9)
	}
	if got.Rank != "preferred" {
		t.Errorf("Rank = %s, want preferred", got.Rank)
	}
	if len(got.Aliases) != 2 {
		t.Errorf("Aliases length = %d, want 2", len(got.Aliases))
	}
}

func TestDuckDBGraphStore_SearchNodes(t *testing.T) {
	store := newTestGraphStore(t)

	nodes := []*model.Node{
		testNode("n1", "Person", "Alice Smith", "test"),
		testNode("n2", "Person", "Bob Jones", "test"),
		testNode("n3", "Concept", "Machine learning", "test"),
	}
	for _, n := range nodes {
		_, err := store.UpsertNode(n)
		if err != nil {
			t.Fatalf("UpsertNode(%s): %v", n.NodeID, err)
		}
	}

	// Search by LIKE on description using direct query
	rows, err := store.QueryRows("SELECT id, type, description FROM nodes WHERE description LIKE '%Alice%'")
	if err != nil {
		t.Fatalf("QueryRows: %v", err)
	}
	defer rows.Close()

	var found bool
	for rows.Next() {
		var id, typ, desc string
		if err := rows.Scan(&id, &typ, &desc); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if id == "n1" && desc == "Alice Smith" {
			found = true
		}
	}
	if !found {
		t.Error("expected to find node n1 with description containing 'Alice'")
	}
}

func TestDuckDBGraphStore_CreateAndGetEdge(t *testing.T) {
	store := newTestGraphStore(t)

	// Insert two nodes first
	_, _ = store.UpsertNode(testNode("ea", "Person", "Alice", "test"))
	_, _ = store.UpsertNode(testNode("eb", "Person", "Bob", "test"))

	edge := testEdge("edge-1", "ea", "eb", "knows")
	edge.Description = "Alice knows Bob"
	edge.Weight = 1.0
	edge.Source = "test"
	edge.Category = "structured"
	edge.Confidence = 0.8
	edge.Rank = "preferred"

	created, err := store.UpsertEdge(edge)
	if err != nil {
		t.Fatalf("UpsertEdge: %v", err)
	}
	if !created {
		t.Error("expected created=true for new edge")
	}

	// Verify by querying edges table directly
	row := store.DB().QueryRow("SELECT source_id, target_id, relation FROM edges WHERE id = $1", "edge-1")
	var srcID, tgtID, rel string
	if err := row.Scan(&srcID, &tgtID, &rel); err != nil {
		t.Fatalf("query edge: %v", err)
	}
	if srcID != "ea" || tgtID != "eb" || rel != "knows" {
		t.Errorf("edge = (%s, %s, %s), want (ea, eb, knows)", srcID, tgtID, rel)
	}
}

func TestDuckDBGraphStore_GetNeighbors(t *testing.T) {
	store := newTestGraphStore(t)

	// Create nodes
	_, _ = store.UpsertNode(testNode("hub", "Person", "Hub", "test"))
	_, _ = store.UpsertNode(testNode("spoke1", "Person", "Spoke1", "test"))
	_, _ = store.UpsertNode(testNode("spoke2", "Concept", "Spoke2", "test"))

	// Create edges hub->spoke1 and spoke2->hub
	_, _ = store.UpsertEdge(testEdge("e1", "hub", "spoke1", "connects"))
	_, _ = store.UpsertEdge(testEdge("e2", "spoke2", "hub", "references"))

	results, err := store.Search1Hop("hub", "", 10)
	if err != nil {
		t.Fatalf("Search1Hop: %v", err)
	}

	if len(results) != 2 {
		t.Fatalf("expected 2 neighbors, got %d", len(results))
	}

	// Verify both neighbors are present
	foundSpoke1, foundSpoke2 := false, false
	for _, r := range results {
		if r.NodeID == "spoke1" {
			foundSpoke1 = true
		}
		if r.NodeID == "spoke2" {
			foundSpoke2 = true
		}
	}
	if !foundSpoke1 || !foundSpoke2 {
		t.Errorf("missing neighbors: spoke1=%v spoke2=%v", foundSpoke1, foundSpoke2)
	}
}

func TestDuckDBGraphStore_DeleteNode(t *testing.T) {
	store := newTestGraphStore(t)

	_, err := store.UpsertNode(testNode("del-me", "Person", "To be deleted", "test"))
	if err != nil {
		t.Fatalf("UpsertNode: %v", err)
	}

	// Verify node exists
	_, err = store.GetNode("del-me")
	if err != nil {
		t.Fatalf("GetNode before delete: %v", err)
	}

	// Delete the node
	_, err = store.DB().Exec("DELETE FROM nodes WHERE id = $1", "del-me")
	if err != nil {
		t.Fatalf("delete node: %v", err)
	}

	// Verify node is gone
	_, err = store.GetNode("del-me")
	if err == nil {
		t.Error("expected error getting deleted node, got nil")
	}
}
