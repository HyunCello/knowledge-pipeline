package ingest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// DisambiguationDecision records a single ambiguous-name resolution
// that was made automatically (by channel activity index or other
// non-deterministic means) and needs user review.
//
// Lifecycle:
//   pending → confirmed  (user approves, decision becomes permanent)
//   pending → rejected   (user rejects, next ingest creates separate nodes)
//
// Confirmed decisions are cached and applied directly in future ingests
// without re-evaluating. Rejected decisions are skipped, causing the
// resolver to fall through to the safe default (new node).
type DisambiguationDecision struct {
	// ID is a stable identifier: hash of name+channel.
	ID string `json:"id" yaml:"id"`

	// Name is the ambiguous entity name (e.g., "영훈").
	Name string `json:"name" yaml:"name"`

	// Channel is the channel where the ambiguity occurred.
	Channel string `json:"channel" yaml:"channel"`

	// Candidates is the full list of source URIs that matched.
	Candidates []string `json:"candidates" yaml:"candidates"`

	// ResolvedTo is the source URI that was automatically chosen.
	ResolvedTo string `json:"resolved_to" yaml:"resolved_to"`

	// Method is how the decision was made:
	//   "channel_activity" — data-driven, filtered by channel activity
	//   "context_rule"     — manual YAML rule
	//   "global_disambig"  — global disambiguation map
	//   "source_filter"    — same-source filtering
	Method string `json:"method" yaml:"method"`

	// Status: "pending", "confirmed", "rejected".
	Status string `json:"status" yaml:"status"`

	// Timestamp of the automatic decision.
	Timestamp string `json:"timestamp" yaml:"timestamp"`

	// ReviewedAt is when the user confirmed/rejected (empty if pending).
	ReviewedAt string `json:"reviewed_at,omitempty" yaml:"reviewed_at,omitempty"`

	// ReviewNote is an optional user note when confirming/rejecting.
	ReviewNote string `json:"review_note,omitempty" yaml:"review_note,omitempty"`
}

// DecisionLog persists disambiguation decisions to a YAML file.
// It is thread-safe and supports incremental appends.
type DecisionLog struct {
	mu       sync.Mutex
	filePath string
	// decisions keyed by ID for dedup
	decisions map[string]*DisambiguationDecision
	// confirmed cache: name+channel → resolved URI (for fast lookup)
	confirmed map[string]string
	// rejected set: ID → true (skip in future)
	rejected map[string]bool
}

// NewDecisionLog creates or loads a decision log at the given path.
func NewDecisionLog(filePath string) *DecisionLog {
	dl := &DecisionLog{
		filePath:  filePath,
		decisions: make(map[string]*DisambiguationDecision),
		confirmed: make(map[string]string),
		rejected:  make(map[string]bool),
	}
	dl.load()
	return dl
}

// load reads existing decisions from the file.
func (dl *DecisionLog) load() {
	data, err := os.ReadFile(dl.filePath)
	if err != nil {
		return // file doesn't exist yet — fine
	}
	var wrapper struct {
		Decisions []*DisambiguationDecision `json:"decisions" yaml:"decisions"`
	}
	if err := json.Unmarshal(data, &wrapper); err != nil {
		return
	}
	for _, d := range wrapper.Decisions {
		dl.decisions[d.ID] = d
		if d.Status == "confirmed" {
			dl.confirmed[decisionKey(d.Name, d.Channel)] = d.ResolvedTo
		}
		if d.Status == "rejected" {
			dl.rejected[d.ID] = true
		}
	}
}

// save writes all decisions to the file.
func (dl *DecisionLog) save() error {
	dl.mu.Lock()
	defer dl.mu.Unlock()

	// Sort by ID for stable output
	ids := make([]string, 0, len(dl.decisions))
	for id := range dl.decisions {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	list := make([]*DisambiguationDecision, 0, len(ids))
	for _, id := range ids {
		list = append(list, dl.decisions[id])
	}

	wrapper := struct {
		Decisions []*DisambiguationDecision `json:"decisions" yaml:"decisions"`
	}{Decisions: list}

	data, err := json.MarshalIndent(wrapper, "", "  ")
	if err != nil {
		return err
	}

	// Ensure directory exists
	if dir := filepath.Dir(dl.filePath); dir != "" {
		os.MkdirAll(dir, 0755)
	}
	return os.WriteFile(dl.filePath, data, 0644)
}

// decisionKey creates a cache key from name + channel.
func decisionKey(name, channel string) string {
	return strings.ToLower(strings.TrimSpace(name)) + "|" + strings.ToLower(strings.TrimSpace(channel))
}

// decisionID creates a stable ID from name + channel.
func decisionID(name, channel string) string {
	return fmt.Sprintf("%x", strings.ToLower(strings.TrimSpace(name))+"|"+strings.ToLower(strings.TrimSpace(channel)))
}

// RecordDecision logs a disambiguation decision if it's new or changed.
// If the decision was already confirmed by the user, it's not re-logged.
// If it was rejected, returns false (caller should skip this resolution).
func (dl *DecisionLog) RecordDecision(name, channel string, candidates []string, resolvedTo, method string) bool {
	if dl == nil {
		return true
	}
	dl.mu.Lock()
	defer dl.mu.Unlock()

	id := decisionID(name, channel)

	// Check if rejected — skip resolution
	if dl.rejected[id] {
		return false
	}

	// Check if already confirmed — use cached decision
	if cached, ok := dl.confirmed[decisionKey(name, channel)]; ok {
		// Already confirmed, use the cached value
		_ = cached // caller already has resolvedTo, but we could override
		return true
	}

	// Record new or update existing pending decision
	if existing, ok := dl.decisions[id]; ok {
		// Update if resolvedTo changed
		if existing.ResolvedTo != resolvedTo {
			existing.ResolvedTo = resolvedTo
			existing.Method = method
			existing.Timestamp = time.Now().Format(time.RFC3339)
			existing.Candidates = candidates
		}
		return true
	}

	// New decision
	dl.decisions[id] = &DisambiguationDecision{
		ID:         id,
		Name:       name,
		Channel:    channel,
		Candidates: candidates,
		ResolvedTo: resolvedTo,
		Method:     method,
		Status:     "pending",
		Timestamp:  time.Now().Format(time.RFC3339),
	}
	return true
}

// GetConfirmed returns the confirmed resolution for a name+channel, if any.
// Returns (uri, true) if confirmed, ("", false) otherwise.
func (dl *DecisionLog) GetConfirmed(name, channel string) (string, bool) {
	if dl == nil {
		return "", false
	}
	dl.mu.Lock()
	defer dl.mu.Unlock()
	uri, ok := dl.confirmed[decisionKey(name, channel)]
	return uri, ok
}

// IsRejected returns true if the user rejected a decision for this name+channel.
func (dl *DecisionLog) IsRejected(name, channel string) bool {
	if dl == nil {
		return false
	}
	dl.mu.Lock()
	defer dl.mu.Unlock()
	return dl.rejected[decisionID(name, channel)]
}

// PendingDecisions returns all decisions with status "pending".
func (dl *DecisionLog) PendingDecisions() []*DisambiguationDecision {
	if dl == nil {
		return nil
	}
	dl.mu.Lock()
	defer dl.mu.Unlock()
	var pending []*DisambiguationDecision
	for _, d := range dl.decisions {
		if d.Status == "pending" {
			pending = append(pending, d)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].Timestamp < pending[j].Timestamp
	})
	return pending
}

// ConfirmDecision marks a decision as confirmed by the user.
func (dl *DecisionLog) ConfirmDecision(id string, note string) error {
	if dl == nil {
		return fmt.Errorf("decision log not initialized")
	}
	dl.mu.Lock()
	d, ok := dl.decisions[id]
	if !ok {
		dl.mu.Unlock()
		return fmt.Errorf("decision %s not found", id)
	}
	d.Status = "confirmed"
	d.ReviewedAt = time.Now().Format(time.RFC3339)
	d.ReviewNote = note
	dl.confirmed[decisionKey(d.Name, d.Channel)] = d.ResolvedTo
	dl.mu.Unlock()
	return dl.save()
}

// RejectDecision marks a decision as rejected by the user.
func (dl *DecisionLog) RejectDecision(id string, note string) error {
	if dl == nil {
		return fmt.Errorf("decision log not initialized")
	}
	dl.mu.Lock()
	d, ok := dl.decisions[id]
	if !ok {
		dl.mu.Unlock()
		return fmt.Errorf("decision %s not found", id)
	}
	d.Status = "rejected"
	d.ReviewedAt = time.Now().Format(time.RFC3339)
	d.ReviewNote = note
	dl.rejected[id] = true
	delete(dl.confirmed, decisionKey(d.Name, d.Channel))
	dl.mu.Unlock()
	return dl.save()
}

// Flush saves the decision log to disk.
func (dl *DecisionLog) Flush() error {
	if dl == nil {
		return nil
	}
	return dl.save()
}

// Stats returns counts for logging.
func (dl *DecisionLog) Stats() string {
	if dl == nil {
		return "disabled"
	}
	dl.mu.Lock()
	defer dl.mu.Unlock()
	pending, confirmed, rejected := 0, 0, 0
	for _, d := range dl.decisions {
		switch d.Status {
		case "pending":
			pending++
		case "confirmed":
			confirmed++
		case "rejected":
			rejected++
		}
	}
	return fmt.Sprintf("%d pending, %d confirmed, %d rejected", pending, confirmed, rejected)
}
