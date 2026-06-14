package ingest

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/hyuncello/kg/internal/chunk"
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
	client      *SlackClient
	channelIDs  []string // specific channels to ingest (empty = all)
	limit       int      // per-channel message limit (0 = unlimited)
	dryRun      bool
	incremental bool // if true, only fetch messages newer than last watermark
	graphStore  store.GraphStore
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

// SetIncremental enables incremental mode with a GraphStore for watermark tracking.
func (si *SlackIngester) SetIncremental(gs store.GraphStore) {
	si.incremental = true
	si.graphStore = gs
}

// Ingest runs the full Slack → KG+VDB pipeline.
// Structured metadata (channels, users) goes directly to KG.
// Message content is chunked → embedded to VDB + NER extracted to KG in parallel.
func (si *SlackIngester) Ingest(ctx context.Context, pipeline *IngestPipeline) (*SlackIngestResult, error) {
	result := &SlackIngestResult{}

	// 1. AuthTest — validate token
	authResp, err := si.client.AuthTest(ctx)
	if err != nil {
		return nil, fmt.Errorf("slack auth test: %w", err)
	}
	log.Printf("[slack] Authenticated as %s in workspace %s (%s)", authResp.User, authResp.Team, authResp.URL)

	// 2. GetChannels — fetch all channels + DMs, then filter if channelIDs specified
	allChannels, err := si.client.GetChannels(ctx, "public_channel,private_channel,im,mpim", 0)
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

	// Collect structured nodes (channels, users) and source docs for chunking
	var structNodes []model.Node
	var structEdges []model.Edge
	var sourceDocs []chunk.SourceDoc
	userNodesSeen := make(map[string]bool)

	// 4. Per-channel processing
	totalMessages := 0
	for _, ch := range channels {
		// For DMs, build a readable channel name from the other user's real name
		channelName := ch.Name
		if ch.IsIM && channelName == "" {
			channelName = "dm-" + ch.ID
			if otherUser, ok := userCache[ch.User]; ok {
				dn := otherUser.RealName
				if dn == "" {
					dn = otherUser.Name
				}
				channelName = "dm-" + dn
			}
			// Set ch.Name so MapSlackChannelToNode uses the resolved name
			ch.Name = channelName
		}
		if ch.IsMPIM && channelName == "" {
			channelName = "mpim-" + ch.ID
			ch.Name = channelName
		}

		log.Printf("[slack] Processing channel: %s (%s)", channelName, ch.ID)

		// Resolve oldest watermark for incremental mode
		oldest := ""
		if si.incremental && si.graphStore != nil {
			wm, err := si.graphStore.GetWatermark("slack", ch.ID)
			if err != nil {
				log.Printf("[slack] Warning: could not get watermark for %s: %v", ch.ID, err)
			} else if wm != "" {
				oldest = wm
				log.Printf("[slack] Incremental mode: channel %s oldest=%s", channelName, oldest)
			}
		}

		// a. GetAllChannelHistory — fetch messages (limit + oldest applied)
		msgs, err := si.client.GetAllChannelHistory(ctx, ch.ID, si.limit, oldest)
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

		// Update watermark for this channel with the latest message TS
		if si.incremental && si.graphStore != nil && len(validMsgs) > 0 {
			latestTS := findLatestTS(validMsgs)
			if latestTS != "" {
				if err := si.graphStore.SetWatermark("slack", ch.ID, latestTS); err != nil {
					log.Printf("[slack] Warning: could not set watermark for %s: %v", ch.ID, err)
				} else {
					log.Printf("[slack] Updated watermark for %s: %s", channelName, latestTS)
				}
			}
		}

		// c. Channel node (structured metadata)
		channelNode := MapSlackChannelToNode(ch)
		structNodes = append(structNodes, channelNode)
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
					structNodes = append(structNodes, MapSlackUserToNode(user))
					userNodesSeen[userID] = true
				}
			}
		}

		// e. Build source docs from messages for chunking → VDB+KG pipeline
		for _, msg := range validMsgs {
			authorName := ""
			if user, ok := userCache[msg.User]; ok {
				authorName = user.RealName
				if authorName == "" {
					authorName = user.Name
				}
			}

			sourceURI := fmt.Sprintf("https://slack.com/channels/%s/p%s", ch.ID, strings.ReplaceAll(msg.TS, ".", ""))
			sourceDocs = append(sourceDocs, chunk.SourceDoc{
				ID:      slackNodeID("message", msg.TS),
				Content: msg.Text,
				Meta: map[string]string{
					"channel":    channelName,
					"author":     authorName,
					"source_uri": sourceURI,
				},
			})

			// f. Structured edges: posted_in, authored_by
			authorNodeID := ""
			if msg.User != "" {
				authorNodeID = slackNodeID("user", msg.User)
			}
			msgEdges := BuildSlackMessageEdges(msg, channelNodeID, authorNodeID)
			structEdges = append(structEdges, msgEdges...)
		}
	}

	result.MessagesFetched = totalMessages
	log.Printf("[slack] Generated %d structured nodes, %d edges, %d source docs",
		len(structNodes), len(structEdges), len(sourceDocs))

	// 5. Dry-run check
	if si.dryRun {
		log.Printf("[slack] Dry-run mode: skipping DB writes")
		result.NodesUpserted = len(structNodes)
		result.EdgesUpserted = len(structEdges)
		return result, nil
	}

	// 6. Upsert structured metadata directly to KG
	nodesUpserted, edgesUpserted, err := pipeline.UpsertStructuredNodes(ctx, structNodes, structEdges)
	if err != nil {
		log.Printf("[slack] Error upserting structured nodes: %v", err)
	}
	result.NodesUpserted = nodesUpserted
	result.EdgesUpserted = edgesUpserted
	log.Printf("[slack] Upserted %d structured nodes, %d edges", nodesUpserted, edgesUpserted)

	// 7. Chunk source docs → VDB + NER pipeline
	if len(sourceDocs) > 0 && pipeline.Chunk != nil {
		chunks, err := pipeline.Chunk.Chunk(ctx, "slack", sourceDocs)
		if err != nil {
			log.Printf("[slack] Error chunking source docs: %v", err)
		} else if len(chunks) > 0 {
			vdbCount, nerNodes, nerEdges, err := pipeline.ProcessChunks(ctx, chunks)
			if err != nil {
				log.Printf("[slack] Error in chunk pipeline: %v", err)
			}
			log.Printf("[slack] Chunk pipeline: %d VDB, %d NER nodes, %d NER edges",
				vdbCount, nerNodes, nerEdges)
			result.NodesUpserted += nerNodes
			result.EdgesUpserted += nerEdges
		}
	}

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
// and always excludes social-fun channels. DMs and MPIMs pass the social-fun filter.
func (si *SlackIngester) filterChannels(all []SlackChannel) []SlackChannel {
	idSet := make(map[string]bool)
	for _, id := range si.channelIDs {
		idSet[id] = true
	}

	var filtered []SlackChannel
	for _, ch := range all {
		// DMs and group DMs always pass the social-fun filter
		if !ch.IsIM && !ch.IsMPIM {
			if isSocialFunChannel(ch.Name) {
				continue
			}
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

// findLatestTS returns the highest (most recent) Slack timestamp from a message slice.
// Slack TS values are Unix timestamps with microsecond precision (e.g. "1718400000.000100").
func findLatestTS(msgs []SlackMessage) string {
	if len(msgs) == 0 {
		return ""
	}
	latest := msgs[0].TS
	for _, m := range msgs[1:] {
		if m.TS > latest {
			latest = m.TS
		}
	}
	return latest
}
