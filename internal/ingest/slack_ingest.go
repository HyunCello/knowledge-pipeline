package ingest

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// SlackIngestResult holds counts from a Slack ingest run.
type SlackIngestResult struct {
	ChannelsFetched int
	MessagesFetched int
	UsersFetched    int
	NodesUpserted   int
	EdgesUpserted   int
	Errors          int
}

// SlackIngester fetches data from Slack and inserts it into the KG.
// Phase 1: metadata direct-insert only (channels, users, messages, edges).
// Phase 2: body NER → triple extraction (TBD).
type SlackIngester struct {
	client     *SlackClient
	channelIDs []string // specific channels to ingest (empty = all)
	limit      int      // per-channel message limit (0 = unlimited)
	dryRun     bool
}

// NewSlackIngester creates a new SlackIngester.
func NewSlackIngester(apiToken string, channelIDs []string, limit int, dryRun bool) *SlackIngester {
	return &SlackIngester{
		client:     NewSlackClient(apiToken),
		channelIDs: channelIDs,
		limit:      limit,
		dryRun:     dryRun,
	}
}

// Ingest runs the full Slack → KG pipeline.
func (si *SlackIngester) Ingest(ctx context.Context, gs store.GraphStore) (*SlackIngestResult, error) {
	result := &SlackIngestResult{}

	// 1. AuthTest — validate token
	authResp, err := si.client.AuthTest(ctx)
	if err != nil {
		return nil, fmt.Errorf("slack auth test: %w", err)
	}
	log.Printf("[slack] Authenticated as %s in workspace %s (%s)", authResp.User, authResp.Team, authResp.URL)

	// 2. GetChannels — fetch all channels, then filter if channelIDs specified
	allChannels, err := si.client.GetChannels(ctx, "public_channel,private_channel", 0)
	if err != nil {
		return nil, fmt.Errorf("fetch channels: %w", err)
	}

	channels := si.filterChannels(allChannels)
	result.ChannelsFetched = len(channels)
	log.Printf("[slack] Ingesting %d channels (filtered from %d total)", len(channels), len(allChannels))

	// 3. GetUsersList — build user cache map (userID → SlackUser)
	users, err := si.client.GetUsersList(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch users: %w", err)
	}
	userCache := make(map[string]SlackUser)
	for _, u := range users {
		if !u.Deleted {
			userCache[u.ID] = u
		}
	}
	result.UsersFetched = len(userCache)
	log.Printf("[slack] Cached %d users", len(userCache))

	// Collect all nodes and edges
	var nodes []model.Node
	var edges []model.Edge
	userNodesSeen := make(map[string]bool)

	// 4. Per-channel processing
	totalMessages := 0
	for _, ch := range channels {
		log.Printf("[slack] Processing channel: %s (%s)", ch.Name, ch.ID)

		// a. GetAllChannelHistory — fetch messages (limit applied)
		msgs, err := si.client.GetAllChannelHistory(ctx, ch.ID, si.limit)
		if err != nil {
			log.Printf("[slack] Error fetching history for channel %s: %v", ch.ID, err)
			result.Errors++
			continue
		}

		// b. Collect thread replies for non-bot messages with thread_ts
		var threadMsgs []SlackMessage
		for _, msg := range msgs {
			if shouldSkipMessage(msg) {
				continue
			}
			if msg.ThreadTS != "" && msg.TS != msg.ThreadTS && msg.SubType != "bot_message" {
				replies, err := si.client.GetThreadReplies(ctx, ch.ID, msg.ThreadTS)
				if err != nil {
					log.Printf("[slack] Error fetching thread replies for %s/%s: %v", ch.ID, msg.ThreadTS, err)
					result.Errors++
					continue
				}
				threadMsgs = append(threadMsgs, replies...)
			}
		}

		// Merge thread replies into messages (dedupe by TS)
		msgMap := make(map[string]SlackMessage)
		for _, msg := range msgs {
			if !shouldSkipMessage(msg) {
				msgMap[msg.TS] = msg
			}
		}
		for _, tm := range threadMsgs {
			if !shouldSkipMessage(tm) {
				if _, exists := msgMap[tm.TS]; !exists {
					msgMap[tm.TS] = tm
				}
			}
		}

		// Rebuild message slice from map
		var validMsgs []SlackMessage
		for _, msg := range msgMap {
			validMsgs = append(validMsgs, msg)
		}
		totalMessages += len(validMsgs)

		// c. Channel node
		channelNode := MapSlackChannelToNode(ch)
		nodes = append(nodes, channelNode)
		channelNodeID := channelNode.NodeID

		// d. User nodes from cache (deduped across channels)
		for _, msg := range validMsgs {
			userID := msg.User
			if userID == "" {
				continue
			}
			if !userNodesSeen[userID] {
				user, ok := userCache[userID]
				if ok {
					nodes = append(nodes, MapSlackUserToNode(user))
					userNodesSeen[userID] = true
				}
			}
		}

		// e. Message nodes
		for _, msg := range validMsgs {
			nodes = append(nodes, MapSlackMessageToNode(msg, ch.Name))
		}

		// f. Message edges
		for _, msg := range validMsgs {
			authorNodeID := ""
			if msg.User != "" {
				authorNodeID = slackNodeID("user", msg.User)
			}
			msgEdges := BuildSlackMessageEdges(msg, channelNodeID, authorNodeID)
			edges = append(edges, msgEdges...)
		}

		// Optional: channel → member edges
		// (We could fetch conversations.members here, but for Phase 1 we skip
		// to avoid extra API calls. Members are implicitly connected via posted_in edges.)
	}

	result.MessagesFetched = totalMessages
	log.Printf("[slack] Generated %d nodes, %d edges from Slack data", len(nodes), len(edges))

	// 5. Dry-run check
	if si.dryRun {
		log.Printf("[slack] Dry-run mode: skipping DB writes")
		result.NodesUpserted = len(nodes)
		result.EdgesUpserted = len(edges)
		return result, nil
	}

	// 6. Sequential upsert — error → log + continue
	nodesUpserted := 0
	for _, n := range nodes {
		created, err := gs.UpsertNode(&n)
		if err != nil {
			log.Printf("[slack] Error upserting node %s (type=%s src=%s desc_len=%d prov_len=%d): %v",
				n.NodeID, n.EntityType, n.Source, len(n.Description), len(n.Provenance), err)
			// Debug: dump actual field values for first 5 errors
			if result.Errors < 5 {
				log.Printf("[slack]   DEBUG desc=%q", n.Description)
				log.Printf("[slack]   DEBUG prov=%q", n.Provenance)
				log.Printf("[slack]   DEBUG aliases=%v", n.Aliases)
				log.Printf("[slack]   DEBUG sourceURI=%q rank=%q createdBy=%q", n.SourceURI, n.Rank, n.CreatedBy)
			}
			result.Errors++
			continue
		}
		nodesUpserted++
		if created {
			log.Printf("[slack]   Created node: [%s] %s", n.EntityType, truncateStr(n.Description, 60))
		}
	}
	result.NodesUpserted = nodesUpserted
	log.Printf("[slack] Upserted %d nodes", nodesUpserted)

	edgesUpserted := 0
	for _, e := range edges {
		created, err := gs.UpsertEdge(&e)
		if err != nil {
			log.Printf("[slack] Error upserting edge %s: %v", e.EdgeID, err)
			result.Errors++
			continue
		}
		edgesUpserted++
		if created {
			log.Printf("[slack]   Created edge: %s —%s→ %s", e.SourceID, e.Relation, e.TargetID)
		}
	}
	result.EdgesUpserted = edgesUpserted
	log.Printf("[slack] Upserted %d edges", edgesUpserted)

	return result, nil
}

// socialFunPrefixes lists channel name prefixes for social/fun channels to skip.
var socialFunPrefixes = []string{"99_social-fun", "social-", "잡담", "random", "dogfooding"}

// isSocialFunChannel checks if a channel name matches social-fun patterns.
func isSocialFunChannel(name string) bool {
	lower := strings.ToLower(name)
	for _, prefix := range socialFunPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// filterChannels filters the channel list by channelIDs if specified,
// and always excludes social-fun channels.
func (si *SlackIngester) filterChannels(all []SlackChannel) []SlackChannel {
	idSet := make(map[string]bool)
	for _, id := range si.channelIDs {
		idSet[id] = true
	}

	var filtered []SlackChannel
	for _, ch := range all {
		// Always skip social-fun channels
		if isSocialFunChannel(ch.Name) {
			continue
		}
		// If channelIDs specified, only include matching channels
		if len(si.channelIDs) > 0 {
			if !idSet[ch.ID] && !idSet[ch.Name] {
				continue
			}
		}
		filtered = append(filtered, ch)
	}
	return filtered
}

// shouldSkipMessage returns true for messages that should be excluded from ingest.
func shouldSkipMessage(msg SlackMessage) bool {
	// 1. Subtype-based skips
	switch msg.SubType {
	case "channel_join", "channel_leave", "message_deleted", "bot_message":
		return true
	}

	// 2. Very short messages (reactions, exclamations, emojis)
	if len(strings.TrimSpace(msg.Text)) <= 10 {
		return true
	}

	// 3. URL-only messages (entire text is just a URL with optional whitespace)
	trimmed := strings.TrimSpace(msg.Text)
	if isURLOnly(trimmed) {
		return true
	}

	return false
}

// isURLOnly checks if the text is just a URL (http/https) with optional trailing whitespace.
func isURLOnly(text string) bool {
	if text == "" {
		return false
	}
	// Check if text starts with http:// or https:// and has no non-URL content after
	lower := strings.ToLower(text)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		// After the URL, there should be nothing but whitespace
		// Find end of URL (no spaces inside a URL, but may have trailing text)
		fields := strings.Fields(text)
		if len(fields) == 1 {
			return true
		}
	}
	return false
}

// Ensure model.Node/Edge types are used (compile-time check)
var _ model.Node
var _ model.Edge
