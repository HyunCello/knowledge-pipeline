package main

import (
	"fmt"
	"os"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/store"
	"github.com/hyuncello/kg/internal/store/duckdb"
	"github.com/hyuncello/kg/internal/store/neo4j"
)

// openStores creates a GraphStore and VectorStore based on config.
// When cfg.Neo4j.URI is set, it uses Neo4j; otherwise it falls back to DuckDB.
// Returns (graphStore, vectorStore, cleanup, error).
//
// The cleanup function closes the stores. For DuckDB, the VectorStore shares
// the GraphStore's *sql.DB connection (single-writer constraint), so only the
// GraphStore is closed. For Neo4j, the VectorStore shares the driver, so only
// the GraphStore (driver) is closed.
func openStores(cfg *config.Config, dbPath string) (store.GraphStore, store.VectorStore, func(), error) {
	if cfg.Neo4j.URI != "" {
		return openNeo4jStores(cfg)
	}
	return openDuckDBStores(cfg, dbPath)
}

// openNeo4jStores creates Neo4j-backed stores.
func openNeo4jStores(cfg *config.Config) (store.GraphStore, store.VectorStore, func(), error) {
	password := cfg.Neo4j.Password
	if password == "" {
		password = os.Getenv("NEO4J_PASSWORD")
	}
	if password == "" {
		return nil, nil, nil, fmt.Errorf("neo4j password not set: set NEO4J_PASSWORD env var or neo4j.password in config")
	}
	gs, err := neo4j.NewGraphStore(cfg.Neo4j.URI, cfg.Neo4j.Username, password)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open neo4j graph store: %w", err)
	}
	// VectorStore shares the driver
	vs, err := neo4j.NewVectorStore(
		gs.Driver(),
		cfg.Embedding.APIBase,
		cfg.Embedding.Model,
		cfg.Embedding.APIKey,
		cfg.Embedding.Dimension,
	)
	if err != nil {
		gs.Close()
		return nil, nil, nil, fmt.Errorf("open neo4j vector store: %w", err)
	}
	cleanup := func() { gs.Close() }
	// Return as interfaces
	var graphStore store.GraphStore = gs
	var vectorStore store.VectorStore = vs
	return graphStore, vectorStore, cleanup, nil
}

// openDuckDBStores creates DuckDB-backed stores (the original behavior).
func openDuckDBStores(cfg *config.Config, dbPath string) (store.GraphStore, store.VectorStore, func(), error) {
	if dbPath == "" {
		dbPath = cfg.DBPath
	}
	gs, err := duckdb.NewGraphStore(dbPath)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open duckdb graph store: %w", err)
	}
	// Share GraphStore's *sql.DB — DuckDB is single-writer per file.
	vs, err := duckdb.NewVectorStoreFromDB(
		gs.DB(),
		cfg.Embedding.APIBase,
		cfg.Embedding.Model,
		cfg.Embedding.APIKey,
		cfg.Embedding.Dimension,
	)
	if err != nil {
		gs.Close()
		return nil, nil, nil, fmt.Errorf("open duckdb vector store: %w", err)
	}
	cleanup := func() { gs.Close() }
	// Return as interfaces
	var graphStore store.GraphStore = gs
	var vectorStore store.VectorStore = vs
	return graphStore, vectorStore, cleanup, nil
}

// openGraphStoreOnly creates just a GraphStore based on config (no VectorStore).
// Used by commands that only need graph operations (stats, hop, get-node, etc.).
func openGraphStoreOnly(cfg *config.Config, dbPath string) (store.GraphStore, func(), error) {
	if cfg.Neo4j.URI != "" {
		password := cfg.Neo4j.Password
		if password == "" {
			password = os.Getenv("NEO4J_PASSWORD")
		}
		if password == "" {
			return nil, nil, fmt.Errorf("neo4j password not set: set NEO4J_PASSWORD env var or neo4j.password in config")
		}
		gs, err := neo4j.NewGraphStore(cfg.Neo4j.URI, cfg.Neo4j.Username, password)
		if err != nil {
			return nil, nil, fmt.Errorf("open neo4j graph store: %w", err)
		}
		var graphStore store.GraphStore = gs
		return graphStore, func() { gs.Close() }, nil
	}

	if dbPath == "" {
		dbPath = cfg.DBPath
	}
	gs, err := duckdb.NewGraphStore(dbPath)
	if err != nil {
		return nil, nil, fmt.Errorf("open duckdb graph store: %w", err)
	}
	var graphStore store.GraphStore = gs
	return graphStore, func() { gs.Close() }, nil
}
