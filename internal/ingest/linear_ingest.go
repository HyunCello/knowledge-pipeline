package ingest

import (
	"context"
	"fmt"
	"log"
	"unicode/utf8"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// DefaultTeamID is the SW2 team ID.
const DefaultTeamID = "4b31f949-d74c-4ee6-a857-65e449ffef80"

// LinearIngester fetches data from Linear and inserts it into the KG.
type LinearIngester struct {
	client *LinearClient
	teamID string
	limit  int
	dryRun bool
}

// NewLinearIngester creates a new LinearIngester.
func NewLinearIngester(apiKey, teamID string, limit int, dryRun bool) *LinearIngester {
	return &LinearIngester{
		client: NewLinearClient(apiKey),
		teamID: teamID,
		limit:  limit,
		dryRun: dryRun,
	}
}

// IngestResult holds counts from an ingest run.
type IngestResult struct {
	TeamFetched     bool
	IssuesFetched   int
	ProjectsFetched int
	UsersFetched    int
	NodesUpserted   int
	EdgesUpserted   int
}

// Ingest runs the full Linear → KG pipeline.
func (li *LinearIngester) Ingest(ctx context.Context, gs store.GraphStore) (*IngestResult, error) {
	result := &IngestResult{}

	// 1. Fetch team info
	team, err := li.client.GetTeam(ctx, li.teamID)
	if err != nil {
		return nil, fmt.Errorf("fetch team: %w", err)
	}
	result.TeamFetched = true
	log.Printf("Fetched team: %s (%s)", team.Name, team.Key)

	// 2. Fetch issues with pagination
	issues, err := li.client.GetIssues(ctx, li.teamID, li.limit)
	if err != nil {
		return nil, fmt.Errorf("fetch issues: %w", err)
	}
	result.IssuesFetched = len(issues)
	log.Printf("Fetched %d issues", len(issues))

	// 3. Fetch projects
	projects, err := li.client.GetProjects(ctx, li.teamID)
	if err != nil {
		return nil, fmt.Errorf("fetch projects: %w", err)
	}
	result.ProjectsFetched = len(projects)
	log.Printf("Fetched %d projects", len(projects))

	// 4. Fetch users
	users, err := li.client.GetUsers(ctx, li.teamID)
	if err != nil {
		return nil, fmt.Errorf("fetch users: %w", err)
	}
	result.UsersFetched = len(users)
	log.Printf("Fetched %d users", len(users))

	// 5. Build nodes
	var nodes []model.Node

	nodes = append(nodes, MapTeamToNode(*team))

	for _, u := range users {
		nodes = append(nodes, MapUserToNode(u))
	}
	for _, p := range projects {
		nodes = append(nodes, MapProjectToNode(p))
	}
	for _, iss := range issues {
		nodes = append(nodes, MapIssueToNode(iss))
	}

	// Dedupe states and labels
	stateMap := make(map[string]LinearState)
	labelMap := make(map[string]LinearLabel)
	for _, iss := range issues {
		if iss.State.ID != "" {
			stateMap[iss.State.ID] = iss.State
		}
		for _, l := range iss.Labels.Nodes {
			labelMap[l.ID] = l
		}
	}
	for _, s := range stateMap {
		nodes = append(nodes, MapStateToNode(s))
	}
	for _, l := range labelMap {
		nodes = append(nodes, MapLabelToNode(l))
	}

	// 6. Build edges
	var edges []model.Edge

	edges = append(edges, BuildTeamEdges(*team, users)...)
	for _, p := range projects {
		edges = append(edges, BuildProjectEdges(p)...)
	}
	for _, iss := range issues {
		edges = append(edges, BuildIssueEdges(iss)...)
	}

	log.Printf("Generated %d nodes, %d edges from Linear data", len(nodes), len(edges))

	if li.dryRun {
		log.Printf("Dry-run mode: skipping DB writes")
		result.NodesUpserted = len(nodes)
		result.EdgesUpserted = len(edges)
		return result, nil
	}

	// 7. Upsert nodes
	nodesUpserted := 0
	for _, n := range nodes {
		created, err := gs.UpsertNode(&n)
		if err != nil {
			log.Printf("Error upserting node %s: %v", n.NodeID, err)
			continue
		}
		nodesUpserted++
		if created {
			log.Printf("  Created node: [%s] %s", n.EntityType, truncateStr(n.Description, 60))
		}
	}
	result.NodesUpserted = nodesUpserted
	log.Printf("Upserted %d nodes", nodesUpserted)

	// 8. Upsert edges
	edgesUpserted := 0
	for _, e := range edges {
		created, err := gs.UpsertEdge(&e)
		if err != nil {
			log.Printf("Error upserting edge %s: %v", e.EdgeID, err)
			continue
		}
		edgesUpserted++
		if created {
			log.Printf("  Created edge: %s —%s→ %s", e.SourceID, e.Relation, e.TargetID)
		}
	}
	result.EdgesUpserted = edgesUpserted
	log.Printf("Upserted %d edges", edgesUpserted)

	return result, nil
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	i := maxLen
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i] + "..."
}
