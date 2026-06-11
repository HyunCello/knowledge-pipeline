package ingest

import (
	"context"
	"fmt"
	"log"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// Default 조회 DB and 종료 DB IDs
const (
	DefaultNotionScheduleDB = "3568891f-92a7-8043-85c2-d5796c1e7f62"
	DefaultNotionReviewDB   = "35a8891f-92a7-802b-b5ff-fe572b661370"
)

// NotionIngestResult holds counts from a Notion ingest run.
type NotionIngestResult struct {
	SchedulePagesFetched int
	ReviewPagesFetched   int
	NodesUpserted        int
	EdgesUpserted        int
}

// NotionIngester fetches data from Notion and inserts it into the KG.
type NotionIngester struct {
	client  *NotionClient
	dbs     []string // database IDs to ingest
	limit   int
	dryRun  bool
}

// NewNotionIngester creates a new NotionIngester.
func NewNotionIngester(apiKey string, dbs []string, limit int, dryRun bool) *NotionIngester {
	return &NotionIngester{
		client: NewNotionClient(apiKey),
		dbs:    dbs,
		limit:  limit,
		dryRun: dryRun,
	}
}

// Ingest runs the full Notion → KG pipeline.
func (ni *NotionIngester) Ingest(ctx context.Context, gs store.GraphStore) (*NotionIngestResult, error) {
	result := &NotionIngestResult{}

	// Default to both DBs if none specified
	if len(ni.dbs) == 0 {
		ni.dbs = []string{DefaultNotionScheduleDB, DefaultNotionReviewDB}
	}

	// Fetch pages from all specified databases
	var allPages []NotionPage
	for _, dbID := range ni.dbs {
		log.Printf("[notion] Querying database %s...", dbID[:8]+"...")
		pages, err := ni.client.QueryDatabase(ctx, dbID, ni.limit)
		if err != nil {
			return nil, fmt.Errorf("query database %s: %w", dbID[:8]+"...", err)
		}
		log.Printf("[notion] Fetched %d pages from DB %s...", len(pages), dbID[:8]+"...")

		if dbID == DefaultNotionScheduleDB {
			result.SchedulePagesFetched = len(pages)
		} else if dbID == DefaultNotionReviewDB {
			result.ReviewPagesFetched = len(pages)
		}

		allPages = append(allPages, pages...)
	}

	log.Printf("[notion] Total pages fetched: %d", len(allPages))

	// Build nodes from pages
	var nodes []model.Node
	personSeen := make(map[string]bool)

	// Create database nodes
	for _, dbID := range ni.dbs {
		db := NotionDatabase{
			ID:  dbID,
			URL: fmt.Sprintf("https://www.notion.so/%s", dbID[:8]),
		}
		nodes = append(nodes, MapDatabaseToNode(db))
	}

	// Create page nodes and person nodes
	for _, page := range allPages {
		nodes = append(nodes, MapPageToNode(page))

		// Create person nodes from people properties
		personNodes := BuildPersonNodes(page)
		for _, pn := range personNodes {
			if !personSeen[pn.NodeID] {
				nodes = append(nodes, pn)
				personSeen[pn.NodeID] = true
			}
		}
	}

	// Build edges from pages
	var edges []model.Edge
	for _, page := range allPages {
		edges = append(edges, BuildPageEdges(page)...)
	}

	log.Printf("[notion] Generated %d nodes, %d edges from Notion data", len(nodes), len(edges))

	if ni.dryRun {
		log.Printf("[notion] Dry-run mode: skipping DB writes")
		result.NodesUpserted = len(nodes)
		result.EdgesUpserted = len(edges)
		return result, nil
	}

	// Need GraphStore for actual writes
	if gs == nil {
		return nil, fmt.Errorf("GraphStore is required for non-dry-run ingest")
	}

	// Upsert nodes
	nodesUpserted := 0
	for _, n := range nodes {
		created, err := gs.UpsertNode(&n)
		if err != nil {
			log.Printf("[notion] Error upserting node %s: %v", n.NodeID, err)
			continue
		}
		nodesUpserted++
		if created {
			log.Printf("[notion]   Created node: [%s] %s", n.EntityType, truncateStr(n.Description, 60))
		}
	}
	result.NodesUpserted = nodesUpserted
	log.Printf("[notion] Upserted %d nodes", nodesUpserted)

	// Upsert edges
	edgesUpserted := 0
	for _, e := range edges {
		created, err := gs.UpsertEdge(&e)
		if err != nil {
			log.Printf("[notion] Error upserting edge %s: %v", e.EdgeID, err)
			continue
		}
		edgesUpserted++
		if created {
			log.Printf("[notion]   Created edge: %s —%s→ %s", e.SourceID, e.Relation, e.TargetID)
		}
	}
	result.EdgesUpserted = edgesUpserted
	log.Printf("[notion] Upserted %d edges", edgesUpserted)

	return result, nil
}
