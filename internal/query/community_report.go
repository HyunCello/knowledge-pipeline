package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hyuncello/kg/internal/store"
)

// CommunityReportGenerator produces LLM-generated summaries for detected
// communities in the knowledge graph. It is OpenAI-compatible: point apiBase
// at any /v1 endpoint and set model + apiKey accordingly.
type CommunityReportGenerator struct {
	apiBase    string
	model      string
	apiKey     string
	httpClient *http.Client
}

// NewCommunityReportGenerator creates a generator backed by an LLM API.
func NewCommunityReportGenerator(apiBase, model, apiKey string) *CommunityReportGenerator {
	return &CommunityReportGenerator{
		apiBase:    apiBase,
		model:      model,
		apiKey:     apiKey,
		httpClient: &http.Client{Timeout: 120 * time.Second},
	}
}

// entityInfo is a lightweight view of a node used for prompt construction.
type entityInfo struct {
	ID          string
	EntityType  string
	Description string
}

// GenerateReport produces a single community report by fetching member nodes,
// building an LLM prompt from their types/descriptions, calling the LLM, and
// persisting the result. Returns the saved report.
func (g *CommunityReportGenerator) GenerateReport(ss store.SearchStore, gs store.GraphStore, communityID int) (*CommunityReport, error) {
	if g.apiBase == "" {
		return nil, fmt.Errorf("community report: API base not configured")
	}

	members, err := GetCommunityMembers(ss, communityID)
	if err != nil {
		return nil, fmt.Errorf("community report %d: get members: %w", communityID, err)
	}
	if len(members) == 0 {
		return nil, fmt.Errorf("community report %d: no members", communityID)
	}

	// Fetch node info for each member. Sort first for deterministic ordering.
	sorted := make([]string, len(members))
	copy(sorted, members)
	sort.Strings(sorted)

	entities := make([]entityInfo, 0, len(sorted))
	for _, id := range sorted {
		node, err := gs.GetNode(id)
		if err != nil || node == nil {
			// Skip missing nodes but keep going — partial coverage is fine.
			entities = append(entities, entityInfo{ID: id})
			continue
		}
		entities = append(entities, entityInfo{
			ID:          node.NodeID,
			EntityType:  node.EntityType,
			Description: node.Description,
		})
	}

	prompt := buildCommunityReportPrompt(communityID, entities)
	systemMsg := "You are a knowledge graph summarization engine. Analyze the given entities and produce a concise community report as JSON only."
	content, err := g.callLLM(systemMsg, prompt)
	if err != nil {
		return nil, fmt.Errorf("community report %d: LLM call: %w", communityID, err)
	}

	report, err := parseCommunityReportResponse(content)
	if err != nil {
		return nil, fmt.Errorf("community report %d: parse response: %w", communityID, err)
	}
	report.CommunityID = communityID

	if err := UpsertCommunityReport(ss, report); err != nil {
		return nil, fmt.Errorf("community report %d: save: %w", communityID, err)
	}

	log.Printf("[community-report] generated report for community %d (%d members): %q", communityID, len(members), report.Title)
	return report, nil
}

// GenerateAllReports generates reports for every community in the store using
// a worker pool of `concurrency` goroutines (default 4). Communities that
// already have a report are skipped — force-regeneration is handled at the
// CLI level by calling DeleteCommunityReports first. Partial failures are
// logged and do not abort the batch; the returned error is nil unless listing
// communities fails.
func (g *CommunityReportGenerator) GenerateAllReports(ss store.SearchStore, gs store.GraphStore, concurrency int) ([]CommunityReport, error) {
	if concurrency < 1 {
		concurrency = 4
	}

	communities, err := ListCommunities(ss)
	if err != nil {
		return nil, fmt.Errorf("generate all reports: list communities: %w", err)
	}
	if len(communities) == 0 {
		log.Printf("[community-report] no communities to report on")
		return nil, nil
	}

	// Filter out communities that already have reports.
	var pending []Community
	skipped := 0
	for _, c := range communities {
		if existing, _ := GetCommunityReport(ss, c.ID); existing != nil {
			skipped++
			continue
		}
		pending = append(pending, c)
	}
	log.Printf("[community-report] %d communities total, %d skipped (already have reports), %d to generate", len(communities), skipped, len(pending))
	if len(pending) == 0 {
		return nil, nil
	}

	// Worker pool
	type job struct {
		communityID int
	}
	type result struct {
		report *CommunityReport
		err    error
		id     int
	}

	jobs := make(chan job, len(pending))
	results := make(chan result, len(pending))

	var wg sync.WaitGroup
	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				r, err := g.GenerateReport(ss, gs, j.communityID)
				results <- result{report: r, err: err, id: j.communityID}
			}
		}()
	}

	for _, c := range pending {
		jobs <- job{communityID: c.ID}
	}
	close(jobs)

	go func() {
		wg.Wait()
		close(results)
	}()

	var reports []CommunityReport
	var errs []error
	done := 0
	for res := range results {
		done++
		if res.err != nil {
			errs = append(errs, fmt.Errorf("community %d: %w", res.id, res.err))
			log.Printf("[community-report] [%d/%d] FAILED community %d: %v", done, len(pending), res.id, res.err)
			continue
		}
		if res.report != nil {
			reports = append(reports, *res.report)
			log.Printf("[community-report] [%d/%d] ok community %d: %q", done, len(pending), res.id, res.report.Title)
		}
	}

	if len(errs) > 0 {
		log.Printf("[community-report] completed with %d successes and %d failures", len(reports), len(errs))
		return reports, fmt.Errorf("generate all reports: %d/%d failed (first: %w)", len(errs), len(pending), errs[0])
	}
	log.Printf("[community-report] completed: %d reports generated", len(reports))
	return reports, nil
}

// callLLM posts a chat completion request to the OpenAI-compatible endpoint
// and returns the assistant message content.
func (g *CommunityReportGenerator) callLLM(systemMsg, userMsg string) (string, error) {
	reqBody := map[string]any{
		"model": g.model,
		"messages": []map[string]string{
			{"role": "system", "content": systemMsg},
			{"role": "user", "content": userMsg},
		},
		"temperature": 0.3,
		"max_tokens":  1024,
	}
	reqJSON, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequest("POST", g.apiBase+"/chat/completions", bytes.NewReader(reqJSON))
	if err != nil {
		return "", fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "hyuncello-kg/0.1.0")
	if g.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+g.apiKey)
	}

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("API call: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		preview := string(body)
		if len(preview) > 200 {
			preview = preview[:200]
		}
		return "", fmt.Errorf("API status %d: %s", resp.StatusCode, preview)
	}

	var respData struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respData); err != nil {
		return "", fmt.Errorf("decode response: %w", err)
	}
	if len(respData.Choices) == 0 {
		return "", fmt.Errorf("empty choices in response")
	}
	return respData.Choices[0].Message.Content, nil
}

// buildCommunityReportPrompt constructs the user prompt listing all entities
// in the community with their types and descriptions.
func buildCommunityReportPrompt(communityID int, entities []entityInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Community #%d contains the following %d entities:\n\n", communityID, len(entities))
	for i, e := range entities {
		desc := e.Description
		if desc == "" {
			desc = "(no description)"
		}
		etype := e.EntityType
		if etype == "" {
			etype = "unknown"
		}
		fmt.Fprintf(&b, "%d. %s [type: %s] — %s\n", i+1, e.ID, etype, desc)
	}
	b.WriteString("\nGenerate a community report as JSON with this exact schema:\n")
	b.WriteString(`{"title": "<short descriptive title>", "summary": "<2-3 sentence summary of what this community represents>", "key_entities": ["<top 5-10 most important entity IDs from the list above>"]}` + "\n\n")
	b.WriteString("Rules:\n")
	b.WriteString("- title: short, descriptive name for the community's theme (a few words)\n")
	b.WriteString("- summary: 2-3 sentences describing the shared theme or relationships among these entities\n")
	b.WriteString("- key_entities: 5 to 10 entity IDs from the list above, ordered by importance/centrality\n")
	b.WriteString("- Return ONLY the JSON object, no markdown, no explanation\n")
	return b.String()
}

// parseCommunityReportResponse extracts the report JSON from the LLM output,
// tolerating markdown code-block wrapping.
func parseCommunityReportResponse(content string) (*CommunityReport, error) {
	content = strings.TrimSpace(content)

	// Strip markdown code fences if present.
	if strings.HasPrefix(content, "```") {
		// Remove opening fence line (``` or ```json).
		if idx := strings.Index(content, "\n"); idx != -1 {
			content = content[idx+1:]
		}
		content = strings.TrimSuffix(content, "```")
		content = strings.TrimSpace(content)
	}

	// If there's still surrounding text, try to isolate the JSON object.
	if !strings.HasPrefix(content, "{") {
		if start := strings.Index(content, "{"); start != -1 {
			if end := strings.LastIndex(content, "}"); end != -1 && end > start {
				content = content[start : end+1]
			}
		}
	}

	var parsed struct {
		Title       string   `json:"title"`
		Summary     string   `json:"summary"`
		KeyEntities []string `json:"key_entities"`
	}
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		return nil, fmt.Errorf("parse JSON: %w (content: %q)", err, truncate(content, 200))
	}

	if parsed.Title == "" {
		return nil, fmt.Errorf("empty title in response")
	}

	return &CommunityReport{
		Title:       parsed.Title,
		Summary:     parsed.Summary,
		KeyEntities: parsed.KeyEntities,
	}, nil
}

// UpsertCommunityReport inserts or replaces a community report via the SearchStore.
func UpsertCommunityReport(ss store.SearchStore, report *CommunityReport) error {
	keyEntitiesJSON, err := json.Marshal(report.KeyEntities)
	if err != nil {
		return fmt.Errorf("marshal key_entities: %w", err)
	}
	return ss.ClearAndSaveCommunityReports([]store.CommunityReportData{
		{
			CommunityID: report.CommunityID,
			Title:       report.Title,
			Summary:     report.Summary,
			KeyEntities: string(keyEntitiesJSON),
		},
	})
}

// GetCommunityReport reads a single community report from the store. Returns
// (nil, nil) if no report exists for the given community.
func GetCommunityReport(ss store.SearchStore, communityID int) (*CommunityReport, error) {
	title, summary, err := ss.GetCommunityReportTitleSummary(communityID)
	if err != nil {
		return nil, fmt.Errorf("get community report %d: %w", communityID, err)
	}
	if title == "" && summary == "" {
		return nil, nil
	}
	// Note: key_entities are not returned by GetCommunityReportTitleSummary.
	// For full key_entities, a separate method would be needed. For now, we
	// return the report with title+summary only (sufficient for skip-check).
	return &CommunityReport{
		CommunityID: communityID,
		Title:       title,
		Summary:     summary,
	}, nil
}

// DeleteCommunityReports removes all community reports from the store.
func DeleteCommunityReports(ss store.SearchStore) error {
	return ss.ClearAndSaveCommunityReports(nil)
}
