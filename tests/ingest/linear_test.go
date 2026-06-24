package ingest_test

import (
	"context"
	"os"
	"testing"

	"github.com/hyuncello/kg/internal/ingest/linear"
)

func TestLinearDryRun(t *testing.T) {
	apiKey := os.Getenv("LINEAR_API_KEY")
	if apiKey == "" {
		t.Skip("LINEAR_API_KEY not set, skipping integration test")
	}

	ingester := linear.NewLinearIngester(
		apiKey,
		linear.DefaultTeamID,
		3,    // limit: only fetch 3 issues for test
		true, // dry-run
	)

	result, err := ingester.Ingest(context.Background(), nil /* nil GraphStore for dry-run */)
	if err != nil {
		t.Fatalf("Ingest failed: %v", err)
	}

	if !result.TeamFetched {
		t.Error("expected TeamFetched=true")
	}
	if result.IssuesFetched > 3 {
		t.Errorf("expected at most 3 issues, got %d", result.IssuesFetched)
	}
	if result.NodesUpserted == 0 {
		t.Error("expected some nodes in dry-run")
	}
	t.Logf("Dry-run result: team=%v, issues=%d, projects=%d, users=%d, nodes=%d, edges=%d",
		result.TeamFetched, result.IssuesFetched, result.ProjectsFetched,
		result.UsersFetched, result.NodesUpserted, result.EdgesUpserted)
}
