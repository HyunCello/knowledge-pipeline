package linear

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/ingest"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// DefaultTeamID is the SW2 team ID.
const DefaultTeamID = "4b31f949-d74c-4ee6-a857-65e449ffef80"

// LinearIngester fetches data from Linear and inserts it into the KG+VDB.
type LinearIngester struct {
	client      *LinearClient
	teamID      string
	limit       int
	dryRun      bool
	incremental bool
	graphStore  store.GraphStore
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

// SetIncremental enables incremental mode with a GraphStore for watermark tracking.
func (li *LinearIngester) SetIncremental(gs store.GraphStore) {
	li.incremental = true
	li.graphStore = gs
}

// IngestResult holds counts from an ingest run.
type IngestResult struct {
	TeamFetched     bool
	IssuesFetched   int
	ProjectsFetched int
	UsersFetched    int
	NodesUpserted   int
	EdgesUpserted   int
	VDBChunks       int
}

// Ingest runs the full Linear → KG+VDB pipeline.
// Structured metadata (team, users, projects, issues, states, labels) → KG directly.
// Issue descriptions → chunk → VDB+NER in parallel.
func (li *LinearIngester) Ingest(ctx context.Context, pipeline *ingest.IngestPipeline) (*IngestResult, error) {
	result := &IngestResult{}

	// 1. Fetch team info
	team, err := li.client.GetTeam(ctx, li.teamID)
	if err != nil {
		return nil, fmt.Errorf("fetch team: %w", err)
	}
	result.TeamFetched = true
	log.Printf("[linear] Fetched team: %s (%s)", team.Name, team.Key)

	// 2. Fetch issues with pagination
	issues, err := li.client.GetIssues(ctx, li.teamID, li.limit)
	if err != nil {
		return nil, fmt.Errorf("fetch issues: %w", err)
	}
	result.IssuesFetched = len(issues)
	log.Printf("[linear] Fetched %d issues", len(issues))

	// 3. Fetch projects
	projects, err := li.client.GetProjects(ctx, li.teamID)
	if err != nil {
		return nil, fmt.Errorf("fetch projects: %w", err)
	}
	result.ProjectsFetched = len(projects)
	log.Printf("[linear] Fetched %d projects", len(projects))

	// 4. Fetch users
	users, err := li.client.GetUsers(ctx, li.teamID)
	if err != nil {
		return nil, fmt.Errorf("fetch users: %w", err)
	}
	result.UsersFetched = len(users)
	log.Printf("[linear] Fetched %d users", len(users))

	// 5. Build structured nodes (team, users, projects, issues, states, labels)
	var structNodes []model.Node
	var structEdges []model.Edge

	structNodes = append(structNodes, MapTeamToNode(*team))
	for _, u := range users {
		structNodes = append(structNodes, MapUserToNode(u))
	}
	for _, p := range projects {
		structNodes = append(structNodes, MapProjectToNode(p))
	}
	for _, iss := range issues {
		structNodes = append(structNodes, MapIssueToNode(iss))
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
		structNodes = append(structNodes, MapStateToNode(s))
	}
	for _, l := range labelMap {
		structNodes = append(structNodes, MapLabelToNode(l))
	}

	// 6. Build structured edges
	structEdges = append(structEdges, BuildTeamEdges(*team, users)...)
	for _, p := range projects {
		structEdges = append(structEdges, BuildProjectEdges(p)...)
	}
	for _, iss := range issues {
		structEdges = append(structEdges, BuildIssueEdges(iss)...)
	}

	// 7. Build source docs from issue descriptions + comments for chunking
	var sourceDocs []chunk.SourceDoc
	for _, iss := range issues {
		var contentParts []string
		if iss.Title != "" {
			contentParts = append(contentParts, iss.Title)
		}
		if iss.Description != "" {
			contentParts = append(contentParts, iss.Description)
		}
		// Fetch comments for this issue
		comments, err := li.client.GetComments(ctx, iss.ID)
		if err != nil {
			log.Printf("[linear] Warning: could not fetch comments for issue %s: %v", iss.ID, err)
		} else {
			for _, c := range comments {
				author := c.User.DisplayName
				if author == "" {
					author = c.User.Name
				}
				contentParts = append(contentParts, fmt.Sprintf("[comment by %s] %s", author, c.Body))
			}
		}
		content := strings.Join(contentParts, "\n\n")
		if content == "" {
			continue
		}
		sourceDocs = append(sourceDocs, chunk.SourceDoc{
			ID:      fmt.Sprintf("linear-issue-%s", iss.ID),
			Content: content,
			Meta: map[string]string{
				"title":      iss.Title,
				"state":      iss.State.Name,
				"source_uri": iss.URL,
			},
		})
	}

	log.Printf("[linear] Generated %d structured nodes, %d edges, %d source docs",
		len(structNodes), len(structEdges), len(sourceDocs))

	if li.dryRun {
		log.Printf("[linear] Dry-run mode: skipping DB writes")
		result.NodesUpserted = len(structNodes)
		result.EdgesUpserted = len(structEdges)
		return result, nil
	}

	// 8. Upsert structured metadata directly to KG
	nodesUpserted, edgesUpserted, err := pipeline.UpsertStructuredNodes(ctx, structNodes, structEdges)
	if err != nil {
		log.Printf("[linear] Error upserting structured nodes: %v", err)
	}
	result.NodesUpserted = nodesUpserted
	result.EdgesUpserted = edgesUpserted
	log.Printf("[linear] Upserted %d structured nodes, %d edges", nodesUpserted, edgesUpserted)

	// Update watermark with current time (ISO 8601) for incremental tracking
	if li.incremental && li.graphStore != nil {
		wm := fmt.Sprintf("%d", time.Now().Unix())
		if err := li.graphStore.SetWatermark("linear", li.teamID, wm); err != nil {
			log.Printf("[linear] Warning: could not set watermark: %v", err)
		} else {
			log.Printf("[linear] Updated watermark for team %s: %s", li.teamID, wm)
		}
	}

	// 9. Chunk issue descriptions → VDB + NER pipeline
	if len(sourceDocs) > 0 && pipeline.Chunk != nil {
		chunks, err := pipeline.Chunk.Chunk(ctx, "linear", sourceDocs)
		if err != nil {
			log.Printf("[linear] Error chunking source docs: %v", err)
		} else if len(chunks) > 0 {
			vdbCount, nerNodes, nerEdges, err := pipeline.ProcessChunks(ctx, chunks)
			if err != nil {
				log.Printf("[linear] Error in chunk pipeline: %v", err)
			}
			log.Printf("[linear] Chunk pipeline: %d VDB, %d NER nodes, %d NER edges",
				vdbCount, nerNodes, nerEdges)
			result.VDBChunks = vdbCount
			result.NodesUpserted += nerNodes
			result.EdgesUpserted += nerEdges
		}
	}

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
