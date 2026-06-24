package ingest_test

import (
	"context"
	"os"
	"testing"

	"github.com/hyuncello/kg/internal/ingest/notion"
)

func TestNotionDryRun(t *testing.T) {
	apiKey := os.Getenv("NOTION_API_KEY")
	if apiKey == "" {
		t.Skip("NOTION_API_KEY not set, skipping integration test")
	}

	ingester := notion.NewNotionIngester(
		apiKey,
		nil, // use default DBs
		3,   // limit: only fetch 3 pages per DB for test
		true, // dry-run
	)

	result, err := ingester.Ingest(context.Background(), nil /* nil GraphStore for dry-run */)
	if err != nil {
		t.Fatalf("Ingest failed: %v", err)
	}

	if result.SchedulePagesFetched == 0 && result.ReviewPagesFetched == 0 {
		t.Error("expected at least some pages fetched")
	}
	if result.NodesUpserted == 0 {
		t.Error("expected some nodes in dry-run")
	}
	t.Logf("Dry-run result: schedule=%d, review=%d, nodes=%d, edges=%d",
		result.SchedulePagesFetched, result.ReviewPagesFetched,
		result.NodesUpserted, result.EdgesUpserted)
}

func TestNotionDryRun_SingleDB(t *testing.T) {
	apiKey := os.Getenv("NOTION_API_KEY")
	if apiKey == "" {
		t.Skip("NOTION_API_KEY not set, skipping integration test")
	}

	ingester := notion.NewNotionIngester(
		apiKey,
		[]string{notion.DefaultNotionScheduleDB},
		2,    // limit
		true, // dry-run
	)

	result, err := ingester.Ingest(context.Background(), nil)
	if err != nil {
		t.Fatalf("Ingest failed: %v", err)
	}

	if result.SchedulePagesFetched == 0 {
		t.Error("expected schedule pages fetched")
	}
	// Review should be 0 since we only queried schedule DB
	if result.ReviewPagesFetched != 0 {
		t.Errorf("expected 0 review pages, got %d", result.ReviewPagesFetched)
	}
}
