package store

import "github.com/hyuncello/kg/internal/model"

// GraphStore defines the interface for knowledge graph CRUD and traversal.
type GraphStore interface {
	// Single read
	GetNode(id string) (*model.Node, error)
	GetNodeByDescription(desc string) (*model.Node, error)

	// Single write — returns (created, error). created=true if new row inserted.
	UpsertNode(n *model.Node) (bool, error)
	UpsertEdge(e *model.Edge) (bool, error)

	// Delete — removes a node and all its edges
	DeleteNode(nodeID string) error

	// Insert (fails on duplicate)
	InsertNode(n *model.Node) error
	InsertEdge(e *model.Edge) error

	// Bulk write — returns upserted count
	BulkInsertNodes(nodes []model.Node) (int, error)
	BulkInsertEdges(edges []model.Edge) (int, error)
	BulkUpsertNodes(nodes []model.Node) (int, error)
	BulkUpsertEdges(edges []model.Edge) (int, error)

	// Graph traversal
	Search1Hop(nodeID string, relation string, limit int) ([]model.HopResult, error)
	Search2Hop(nodeID string, relation string, limit int) ([]model.HopResult, error)

	// Statistics
	Stats() (*model.GraphStats, error)

	// Ingest watermark — tracks last-processed timestamp per source+resource
	// Returns empty string if no watermark exists.
	GetWatermark(source, resourceID string) (string, error)
	SetWatermark(source, resourceID, watermark string) error

	// Lifecycle
	Close() error
}
