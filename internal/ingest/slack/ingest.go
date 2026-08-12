package slack

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/ingest"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// IngestResult holds counts from a Slack ingest run.
type IngestResult struct {
	ChannelsFetched int
	MessagesFetched int
	UsersFetched    int
	NodesUpserted   int
	EdgesUpserted   int
	Errors          int
}

// channelResult holds the output of processing a single channel.
type channelResult struct {
	channelNode model.Node
	directEdges []model.Edge // person→channel, person→person edges (no conversation nodes)
	sourceDocs  []chunk.SourceDoc
	userNodes   []model.Node
	msgCount    int
	convCount   int
	errCount    int
}

// Ingester fetches data from Slack and inserts it into the KG.
// Phase 1: metadata direct-insert only (channels, users, messages, edges).
// Phase 2: body NER → triple extraction (TBD).
type Ingester struct {
	client      *Client
	channelIDs  []string // specific channels to ingest (empty = all)
	limit       int      // per-channel message limit (0 = unlimited)
	dryRun      bool
	incremental bool // if true, only fetch messages newer than last watermark
	graphStore  store.GraphStore
	rawStore    *ingest.RawStore // if set, saves/loads raw data to/from disk
}

// NewIngester creates a new Ingester.
func NewIngester(apiToken string, channelIDs []string, limit int, dryRun bool) *Ingester {
	return &Ingester{
		client:     NewClient(apiToken),
		channelIDs: channelIDs,
		limit:      limit,
		dryRun:     dryRun,
	}
}

// SetIncremental enables incremental mode with a GraphStore for watermark tracking.
func (si *Ingester) SetIncremental(gs store.GraphStore) {
	si.incremental = true
	si.graphStore = gs
}

// SetRawStore enables raw data caching.
func (si *Ingester) SetRawStore(rs *ingest.RawStore) {
	si.rawStore = rs
}

// FetchOnly fetches data from Slack API and saves to RawStore.
// No extraction, no DB writes. Returns the raw data.
func (si *Ingester) FetchOnly(ctx context.Context) (*RawData, error) {
	// 1. AuthTest
	authResp, err := si.client.AuthTest(ctx)
	if err != nil {
		return nil, fmt.Errorf("slack auth test: %w", err)
	}
	log.Printf("[slack] FetchOnly: authenticated as %s in %s", authResp.User, authResp.Team)

	// 2. GetChannels
	allChannels, err := si.client.GetChannels(ctx, "public_channel,private_channel,im,mpim", 0)
	if err != nil {
		return nil, fmt.Errorf("fetch channels: %w", err)
	}
	channels := si.filterChannels(allChannels)
	log.Printf("[slack] FetchOnly: %d channels (from %d total)", len(channels), len(allChannels))

	// 3. GetUsersList
	users, err := si.client.GetUsersList(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch users: %w", err)
	}
	userCache := make(map[string]User)
	for _, u := range users {
		if !u.Deleted {
			userCache[u.ID] = u
		}
	}
	log.Printf("[slack] FetchOnly: %d users cached", len(userCache))

	// 4. Per-channel message fetch (parallel, 5 workers)
	const numWorkers = 5
	type chResult struct {
		msgs ChannelMsgs
		err  error
	}
	results := make(chan chResult, len(channels))
	chChan := make(chan Channel, len(channels))
	for _, ch := range channels {
		chChan <- ch
	}
	close(chChan)

	var wg sync.WaitGroup
	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ch := range chChan {
				// Resolve DM name
				channelName := ch.Name
				if ch.IsIM && channelName == "" {
					if otherUser, ok := userCache[ch.User]; ok {
						dn := otherUser.RealName
						if dn == "" {
							dn = otherUser.Name
						}
						channelName = "dm-" + dn
					} else {
						channelName = "dm-" + ch.ID
					}
				}
				if ch.IsMPIM && channelName == "" {
					channelName = "mpim-" + ch.ID
				}

				msgs, err := si.client.GetAllChannelHistory(ctx, ch.ID, si.limit, "")
				if err != nil {
					log.Printf("[slack] FetchOnly: error fetching %s: %v", channelName, err)
					results <- chResult{err: err}
					continue
				}

				// Fetch thread replies
				var allMsgs []Message
				for _, msg := range msgs {
					if shouldSkipMessage(msg) {
						continue
					}
					allMsgs = append(allMsgs, msg)
					if msg.ThreadTS != "" && msg.TS != msg.ThreadTS && msg.SubType != "bot_message" {
						replies, err := si.client.GetThreadReplies(ctx, ch.ID, msg.ThreadTS)
						if err == nil {
							for _, r := range replies {
								if !shouldSkipMessage(r) {
									allMsgs = append(allMsgs, r)
								}
							}
						}
					}
				}

				// Dedupe by TS
				msgMap := make(map[string]Message)
				for _, m := range allMsgs {
					msgMap[m.TS] = m
				}
				var deduped []Message
				for _, m := range msgMap {
					deduped = append(deduped, m)
				}
				sort.Slice(deduped, func(i, j int) bool {
					return deduped[i].TS < deduped[j].TS
				})

				log.Printf("[slack] FetchOnly: %s → %d messages", channelName, len(deduped))
				results <- chResult{msgs: ChannelMsgs{
					ChannelID:   ch.ID,
					ChannelName: channelName,
					Messages:    deduped,
				}}
			}
		}()
	}

	go func() {
		wg.Wait()
		close(results)
	}()

	var channelMsgs []ChannelMsgs
	for cr := range results {
		if cr.err == nil {
			channelMsgs = append(channelMsgs, cr.msgs)
		}
	}

	rawData := &RawData{
		FetchedAt:   time.Now().Format(time.RFC3339),
		Channels:    channels,
		Users:       users,
		ChannelMsgs: channelMsgs,
	}

	// Save to RawStore
	if si.rawStore != nil {
		path, err := si.rawStore.SaveSource("slack", rawData)
		if err != nil {
			log.Printf("[slack] FetchOnly: warning: save raw failed: %v", err)
		} else {
			log.Printf("[slack] FetchOnly: saved raw data to %s", path)
		}
	}

	totalMsgs := 0
	for _, cm := range channelMsgs {
		totalMsgs += len(cm.Messages)
	}
	log.Printf("[slack] FetchOnly: done — %d channels, %d users, %d messages",
		len(channels), len(userCache), totalMsgs)

	return rawData, nil
}

// IngestFromRaw processes raw Slack data through the extraction pipeline.
// No API calls — uses cached raw data.
// If incremental mode is enabled (si.incremental + si.graphStore), only
// messages newer than the stored watermark are processed.
func (si *Ingester) IngestFromRaw(ctx context.Context, pipeline *ingest.IngestPipeline, rawData *RawData) (*IngestResult, error) {
	result := &IngestResult{}

	// Build user cache — include deleted users so historical mentions resolve.
	userCache := make(map[string]User)
	for _, u := range rawData.Users {
		userCache[u.ID] = u
	}
	result.UsersFetched = len(userCache)
	result.ChannelsFetched = len(rawData.Channels)

	// Build entity resolver from Slack users + channels.
	// This normalizes LLM-extracted names (e.g., "Kim Yu-hyun", "U081FQT6ZB5")
	// to canonical Slack UUIDs, preventing duplicate nodes.
	resolver := BuildResolver(rawData.Users, rawData.Channels)
	RegisterKnownBotPackages(resolver)

	// Build channel activity index from raw data.
	// This enables data-driven disambiguation: when "영훈" is ambiguous,
	// the resolver checks which candidates have been active in the current channel.
	activityIdx := ingest.NewChannelActivityIndex()
	for _, cm := range rawData.ChannelMsgs {
		chName := cm.ChannelName
		for _, msg := range cm.Messages {
			// Message author
			if msg.User != "" {
				activityIdx.AddActivity(chName, fmt.Sprintf("slack://user/%s", msg.User))
			}
			// @mentioned users in text: <@U...>
			for _, m := range mentionRegex.FindAllStringSubmatch(msg.Text, -1) {
				if len(m) >= 2 {
					activityIdx.AddActivity(chName, fmt.Sprintf("slack://user/%s", m[1]))
				}
			}
		}
	}
	resolver.SetChannelActivity(activityIdx)
	log.Printf("[slack] Channel activity index: %s", activityIdx.Stats())

	// Initialize decision log for user review of auto-made disambiguation decisions.
	// Stored in workspace/review/decisions.json (gitignored).
	workspaceDir := filepath.Join(os.Getenv("HOME"), ".hermes/plugins/hyuncello_kg/workspace")
	decisionLogPath := filepath.Join(workspaceDir, "review", "decisions.json")
	decisionLog := ingest.NewDecisionLog(decisionLogPath)
	resolver.SetDecisionLog(decisionLog)
	log.Printf("[slack] Decision log: %s", decisionLog.Stats())

	// Inject resolver into the pipeline's NER adapter if applicable
	if pipeline != nil && pipeline.NER != nil {
		if adapter, ok := pipeline.NER.(*ingest.HybridEntityRelationAdapter); ok {
			adapter.SetResolver(resolver)
			log.Printf("[slack] IngestFromRaw: entity resolver enabled (%d aliases, %d type overrides, %d nameIndex, %d uriIndex)",
				resolver.AliasCount(), resolver.TypeOverrideCount(), resolver.NameIndexCount(), resolver.URICount())
		}
		if adapter, ok := pipeline.NER.(*ingest.LLMEntityRelationAdapter); ok {
			adapter.SetResolver(resolver)
			log.Printf("[slack] IngestFromRaw: entity resolver enabled (%d aliases, %d type overrides, %d nameIndex, %d uriIndex)",
				resolver.AliasCount(), resolver.TypeOverrideCount(), resolver.NameIndexCount(), resolver.URICount())
		}
	}

	// Process each channel's messages
	var structNodes []model.Node
	var structEdges []model.Edge
	var sourceDocs []chunk.SourceDoc
	userNodesSeen := make(map[string]bool)
	totalMessages := 0
	totalConversations := 0

	for _, cm := range rawData.ChannelMsgs {
		// Find channel struct
		var ch Channel
		for _, c := range rawData.Channels {
			if c.ID == cm.ChannelID {
				ch = c
				break
			}
		}
		ch.Name = cm.ChannelName

		// Incremental mode: filter messages newer than watermark
		msgs := cm.Messages
		if si.incremental && si.graphStore != nil {
			wm, err := si.graphStore.GetWatermark("slack", cm.ChannelID)
			if err == nil && wm != "" {
				filtered := make([]Message, 0, len(msgs))
				for _, msg := range msgs {
					if msg.TS > wm {
						filtered = append(filtered, msg)
					}
				}
				msgs = filtered
			}
		}

		// Channel node
		channelNode := MapChannelToNode(ch)
		structNodes = append(structNodes, channelNode)
		channelNodeID := channelNode.NodeID

		// User nodes
		for _, msg := range msgs {
			userID := msg.User
			if userID == "" || userNodesSeen[userID] {
				continue
			}
			userNodesSeen[userID] = true
			if user, ok := userCache[userID]; ok {
				structNodes = append(structNodes, MapUserToNode(user))
			}
		}

		// Conversation windows
		windows := buildThreadAwareWindows(msgs, cm.ChannelID)
		totalConversations += len(windows)
		totalMessages += len(msgs)

		for winIdx, win := range windows {
			_ = winIdx // windowIndex no longer needed without conversation nodes

			// Direct edges: person→channel (spoke_in), person→person (mentioned)
			directEdges := BuildDirectEdges(win, ch, channelNodeID, userCache)
			structEdges = append(structEdges, directEdges...)

			// Build source doc for this conversation window → VDB + NER pipeline
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("[채널: %s] ", cm.ChannelName))
			for i, msg := range win {
				if i > 0 {
					sb.WriteString("\n")
				}
				authorName := ""
				if user, ok := userCache[msg.User]; ok {
					authorName = user.RealName
					if authorName == "" {
						authorName = user.Name
					}
				}
				if authorName == "" {
					authorName = msg.User
				}
				// Resolve mentions in message text: <@U...> → @realName
				resolvedText := ResolveMentionText(resolver, msg.Text)
				// Add timestamp prefix for temporal awareness: [2025-03-15 14:30]
				timePrefix := formatSlackTSToDate(msg.TS)
				if timePrefix != "" {
					sb.WriteString(fmt.Sprintf("[%s %s] %s", timePrefix, authorName, resolvedText))
				} else {
					sb.WriteString(fmt.Sprintf("[%s] %s", authorName, resolvedText))
				}
			}

			sourceURI := fmt.Sprintf("slack://conversation/%s/%s", cm.ChannelID, win[0].TS)

			// Build references: author name → source_uri for Tier 0 resolution
			refs := map[string]string{}
			for _, msg := range win {
				if msg.User == "" {
					continue
				}
				// Find user
				var user *User
				for i := range rawData.Users {
					if rawData.Users[i].ID == msg.User {
						user = &rawData.Users[i]
						break
					}
				}
				if user == nil {
					continue
				}

				uri := fmt.Sprintf("slack://user/%s", msg.User)

				// Full real name (e.g., "천영훈")
				if user.RealName != "" {
					refs[user.RealName] = uri
				}
				// Display name (e.g., "애용이")
				if user.DisplayName != "" && user.DisplayName != user.RealName {
					refs[user.DisplayName] = uri
				}
				// Profile display name
				if user.Profile.DisplayName24 != "" && user.Profile.DisplayName24 != user.RealName && user.Profile.DisplayName24 != user.DisplayName {
					refs[user.Profile.DisplayName24] = uri
				}
				// Slack username (e.g., "arirang2067")
				if user.Name != "" && user.Name != user.RealName && user.Name != user.DisplayName {
					refs[user.Name] = uri
				}
				// Normalized form (성 떼기): "천영훈" → "영훈"
				if user.RealName != "" && resolver != nil {
					normalized, changed := resolver.Normalizer().Normalize(user.RealName)
					if changed && normalized != user.RealName && normalized != "" {
						refs[normalized] = uri
					}
				}
			}
			refsJSON, _ := json.Marshal(refs)

			// Use a deterministic ID for the source doc (no conversation node, but chunk needs an ID)
			docID := fmt.Sprintf("slack:conversation:%s:%s", cm.ChannelID, win[0].TS)
			sourceDocs = append(sourceDocs, chunk.SourceDoc{
				ID:        docID,
				Content:   sb.String(),
				Timestamp: win[0].TS,
				Meta: map[string]string{
					"channel":    cm.ChannelName,
					"source_uri": sourceURI,
					"references": string(refsJSON),
					"valid_from": win[0].TS,
				},
			})

			// Bursting: if this window is a long thread (15+ messages),
			// create individual burst chunks for each message.
			// This preserves individual message context for vector search
			// while the summary chunk above provides the full conversation.
			// Only for channel conversations, not DMs (DMs are naturally long).
			if len(win) >= 15 && !ch.IsIM && !ch.IsMPIM {
				for bi, msg := range win {
					if msg.Text == "" || len(msg.Text) < 10 {
						continue // skip trivial messages
					}
					authorName := ""
					if user, ok := userCache[msg.User]; ok {
						authorName = user.RealName
						if authorName == "" {
							authorName = user.Name
						}
					}
					if authorName == "" {
						authorName = msg.User
					}
					resolvedText := ResolveMentionText(resolver, msg.Text)
					timePrefix := formatSlackTSToDate(msg.TS)
					var burstContent string
					if timePrefix != "" {
						burstContent = fmt.Sprintf("[채널: %s] [%s %s] %s", cm.ChannelName, timePrefix, authorName, resolvedText)
					} else {
						burstContent = fmt.Sprintf("[채널: %s] [%s] %s", cm.ChannelName, authorName, resolvedText)
					}
					burstDocID := fmt.Sprintf("slack:burst:%s:%s:%d", cm.ChannelID, win[0].TS, bi)
					burstRefs := map[string]string{}
					if msg.User != "" {
						if user, ok := userCache[msg.User]; ok {
							uri := fmt.Sprintf("slack://user/%s", msg.User)
							if user.RealName != "" {
								burstRefs[user.RealName] = uri
							}
							if user.Name != "" && user.Name != user.RealName {
								burstRefs[user.Name] = uri
							}
						}
					}
					burstRefsJSON, _ := json.Marshal(burstRefs)
					sourceDocs = append(sourceDocs, chunk.SourceDoc{
						ID:        burstDocID,
						Content:   burstContent,
						Timestamp: msg.TS,
						Meta: map[string]string{
							"channel":        cm.ChannelName,
							"source_uri":     fmt.Sprintf("slack://message/%s/%s", cm.ChannelID, msg.TS),
							"references":     string(burstRefsJSON),
							"valid_from":     msg.TS,
							"parent_doc_id":  docID,
							"burst":          "true",
						},
					})
				}
				log.Printf("[slack] Bursting: thread %s in %s → %d burst chunks", win[0].ThreadTS, cm.ChannelName, len(win))
			}
		}
	}

	result.MessagesFetched = totalMessages
	log.Printf("[slack] IngestFromRaw: %d messages → %d windows, %d structured nodes, %d edges, %d source docs",
		totalMessages, totalConversations, len(structNodes), len(structEdges), len(sourceDocs))

	// Apply limit to sourceDocs (controls how many chunks go through LLM extraction)
	// Random sampling instead of head-slice, so we get diverse channel coverage.
	if si.limit > 0 && len(sourceDocs) > si.limit {
		log.Printf("[slack] IngestFromRaw: sampling %d from %d source docs (random shuffle)", si.limit, len(sourceDocs))
		sourceDocs = shuffleSourceDocs(sourceDocs, si.limit)
	}

	// Dry-run check
	if si.dryRun {
		log.Printf("[slack] IngestFromRaw: dry-run mode, skipping DB writes")
		result.NodesUpserted = len(structNodes)
		result.EdgesUpserted = len(structEdges)
		return result, nil
	}

	// Upsert structured metadata
	nodesUpserted, edgesUpserted, err := pipeline.UpsertStructuredNodes(ctx, structNodes, structEdges)
	if err != nil {
		log.Printf("[slack] IngestFromRaw: error upserting structured nodes: %v", err)
	}
	result.NodesUpserted = nodesUpserted
	result.EdgesUpserted = edgesUpserted
	log.Printf("[slack] IngestFromRaw: upserted %d structured nodes, %d edges", nodesUpserted, edgesUpserted)
	// Chunk → VDB + NER/LLM pipeline
	if len(sourceDocs) > 0 && pipeline.Chunk != nil {
		chunks, err := pipeline.Chunk.Chunk(ctx, "slack", sourceDocs)
		if err != nil {
			log.Printf("[slack] IngestFromRaw: error chunking: %v", err)
		} else if len(chunks) > 0 {
			vdbCount, nerNodes, nerEdges, err := pipeline.ProcessChunks(ctx, chunks)
			if err != nil {
				log.Printf("[slack] IngestFromRaw: error in chunk pipeline: %v", err)
			}
			log.Printf("[slack] IngestFromRaw: chunk pipeline: %d VDB, %d NER nodes, %d NER edges",
				vdbCount, nerNodes, nerEdges)
			result.NodesUpserted += nerNodes
			result.EdgesUpserted += nerEdges
		}
	}

	// Update watermarks for incremental mode
	if si.incremental && si.graphStore != nil {
		for _, cm := range rawData.ChannelMsgs {
			// Find the latest message TS in this channel
			latestTS := ""
			for _, msg := range cm.Messages {
				if msg.TS > latestTS {
					latestTS = msg.TS
				}
			}
			if latestTS != "" {
				if err := si.graphStore.SetWatermark("slack", cm.ChannelID, latestTS); err != nil {
					log.Printf("[slack] Warning: could not set watermark for %s: %v", cm.ChannelID, err)
				}
			}
		}
		log.Printf("[slack] Incremental: watermarks updated for %d channels", len(rawData.ChannelMsgs))
	}

	// Flush decision log after chunk processing
	if decisionLog != nil {
		if err := decisionLog.Flush(); err != nil {
			log.Printf("[slack] Decision log flush: %v", err)
		}
		log.Printf("[slack] Decision log after ingest: %s", decisionLog.Stats())
	}

	return result, nil
}

// Ingest runs the full Slack → KG+VDB pipeline.
// Structured metadata (channels, users) goes directly to KG.
// Message content is chunked → embedded to VDB + NER extracted to KG in parallel.
func (si *Ingester) Ingest(ctx context.Context, pipeline *ingest.IngestPipeline) (*IngestResult, error) {
	result := &IngestResult{}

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

	// 3. GetUsersList — build user cache map (userID → User)
	users, err := si.client.GetUsersList(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch users: %w", err)
	}
	userCache := make(map[string]User)
	for _, u := range users {
		if !u.Deleted {
			userCache[u.ID] = u
		}
	}
	result.UsersFetched = len(userCache)
	log.Printf("[slack] Cached %d users", len(userCache))

	// 4. Per-channel processing — parallel worker pool
	const numWorkers = 5 // concurrent channel fetchers (Slack Tier 3: ~50 req/min)

	results := make(chan channelResult, len(channels))
	chChan := make(chan Channel, len(channels))

	// Feed channels into the work channel
	for _, ch := range channels {
		chChan <- ch
	}
	close(chChan)

	// Launch workers
	var wg sync.WaitGroup
	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for ch := range chChan {
				cr := si.processChannel(ctx, ch, userCache)
				results <- cr
			}
		}(w)
	}

	// Close results channel after all workers finish
	go func() {
		wg.Wait()
		close(results)
	}()

	// Collect results
	var structNodes []model.Node
	var structEdges []model.Edge
	var sourceDocs []chunk.SourceDoc
	userNodesSeen := make(map[string]bool)
	totalMessages := 0
	totalConversations := 0

	for cr := range results {
		// Channel node
		structNodes = append(structNodes, cr.channelNode)

		// User nodes (deduped)
		for _, un := range cr.userNodes {
			if !userNodesSeen[un.NodeID] {
				structNodes = append(structNodes, un)
				userNodesSeen[un.NodeID] = true
			}
		}

		// Direct edges (person→channel, person→person)
		structEdges = append(structEdges, cr.directEdges...)
		sourceDocs = append(sourceDocs, cr.sourceDocs...)

		totalMessages += cr.msgCount
		totalConversations += cr.convCount
		result.Errors += cr.errCount
	}

	result.MessagesFetched = totalMessages
	log.Printf("[slack] %d messages → %d windows, %d structured nodes, %d edges, %d source docs",
		totalMessages, totalConversations, len(structNodes), len(structEdges), len(sourceDocs))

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
func (si *Ingester) filterChannels(all []Channel) []Channel {
	idSet := make(map[string]bool)
	for _, id := range si.channelIDs {
		idSet[id] = true
	}

	var filtered []Channel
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
func shouldSkipMessage(msg Message) bool {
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
func findLatestTS(msgs []Message) string {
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

// conversationWindowSeconds is the max gap between messages in the same conversation.
const conversationWindowSeconds = 300 // 5 minutes

// conversationWindowMaxChars is the max combined text length of a conversation window.
const conversationWindowMaxChars = 3000

// buildThreadAwareWindows groups sorted messages into conversation windows.
// Messages with the same thread_ts are kept together in the same window.
// Non-thread messages use the time-gap/size-based grouping.
// Messages must be pre-sorted by TS ascending.
func buildThreadAwareWindows(msgs []Message, channelID string) [][]Message {
	if len(msgs) == 0 {
		return nil
	}

	var windows [][]Message
	current := []Message{msgs[0]}

	for i := 1; i < len(msgs); i++ {
		msg := msgs[i]
		shouldSplit := false

		// Thread continuity: if current window has messages with the same thread_ts,
		// keep adding to the same window until the thread ends.
		sameThread := false
		if msg.ThreadTS != "" {
			for _, m := range current {
				if m.ThreadTS == msg.ThreadTS || m.TS == msg.ThreadTS {
					sameThread = true
					break
				}
			}
		}

		if !sameThread {
			// Check time gap
			prevTS := current[len(current)-1].TS
			if prevTS != "" && msg.TS != "" {
				prevTime, err1 := parseTSToTime(prevTS)
				nextTime, err2 := parseTSToTime(msg.TS)
				if err1 == nil && err2 == nil {
					gap := nextTime.Sub(prevTime).Seconds()
					if gap > float64(conversationWindowSeconds) {
						shouldSplit = true
					}
				}
			}

			// Check projected size
			projected := 0
			for _, m := range current {
				projected += len(m.Text) + 1
			}
			projected += len(msg.Text) + 1
			if projected > conversationWindowMaxChars {
				shouldSplit = true
			}
		}

		if shouldSplit {
			windows = append(windows, current)
			current = []Message{msg}
		} else {
			current = append(current, msg)
		}
	}
	windows = append(windows, current)

	return windows
}

// parseTSToTime converts a Slack TS string (e.g. "1234567890.123456") to time.Time.
func parseTSToTime(ts string) (time.Time, error) {
	parts := strings.SplitN(ts, ".", 2)
	secs, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	micros := int64(0)
	if len(parts) > 1 {
		microStr := parts[1]
		if len(microStr) > 6 {
			microStr = microStr[:6]
		}
		micros, err = strconv.ParseInt(microStr, 10, 64)
		if err != nil {
			return time.Time{}, err
		}
		for i := len(parts[1]); i < 6; i++ {
			micros *= 10
		}
	}
	return time.Unix(secs, micros*1000), nil
}

// formatSlackTSToDate converts a Slack TS to a human-readable date string.
// Returns "2025-03-15 14:30" format, or empty string on error.
func formatSlackTSToDate(ts string) string {
	t, err := parseTSToTime(ts)
	if err != nil {
		return ""
	}
	return t.Format("2006-01-02 15:04")
}

// processChannel processes a single channel: fetch history, build conversation windows,
// generate nodes/edges/source docs. Called by worker goroutines.
func (si *Ingester) processChannel(ctx context.Context, ch Channel, userCache map[string]User) channelResult {
	var cr channelResult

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
		cr.errCount = 1
		return cr
	}

	// b. Collect thread replies for non-bot messages with thread_ts
	var threadMsgs []Message
	for _, msg := range msgs {
		if shouldSkipMessage(msg) {
			continue
		}
		if msg.ThreadTS != "" && msg.TS != msg.ThreadTS && msg.SubType != "bot_message" {
			replies, err := si.client.GetThreadReplies(ctx, ch.ID, msg.ThreadTS)
			if err != nil {
				log.Printf("[slack] Error fetching thread replies for %s/%s: %v", ch.ID, msg.ThreadTS, err)
				cr.errCount++
				continue
			}
			threadMsgs = append(threadMsgs, replies...)
		}
	}

	// Merge thread replies into messages (dedupe by TS)
	msgMap := make(map[string]Message)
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

	// Rebuild message slice from map and sort by TS
	var validMsgs []Message
	for _, msg := range msgMap {
		validMsgs = append(validMsgs, msg)
	}
	sort.Slice(validMsgs, func(i, j int) bool {
		return validMsgs[i].TS < validMsgs[j].TS
	})
	cr.msgCount = len(validMsgs)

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
	cr.channelNode = MapChannelToNode(ch)
	channelNodeID := cr.channelNode.NodeID

	// d. User nodes from cache (deduped — worker returns all, main goroutine dedupes)
	localUserSeen := make(map[string]bool)
	for _, msg := range validMsgs {
		userID := msg.User
		if userID == "" || localUserSeen[userID] {
			continue
		}
		localUserSeen[userID] = true
		user, ok := userCache[userID]
		if ok {
			cr.userNodes = append(cr.userNodes, MapUserToNode(user))
		}
	}

	// e. Build conversation windows from valid messages
	windows := buildThreadAwareWindows(validMsgs, ch.ID)
	cr.convCount = len(windows)

	for winIdx, win := range windows {
		_ = winIdx

		// Direct edges: person→channel (spoke_in), person→person (mentioned)
		directEdges := BuildDirectEdges(win, ch, channelNodeID, userCache)
		cr.directEdges = append(cr.directEdges, directEdges...)

		// Build source doc for this conversation window → VDB + NER pipeline
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("[채널: %s] ", channelName))
		for i, msg := range win {
			if i > 0 {
				sb.WriteString("\n")
			}
			authorName := ""
			if user, ok := userCache[msg.User]; ok {
				authorName = user.RealName
				if authorName == "" {
					authorName = user.Name
				}
			}
			if authorName == "" {
				authorName = msg.User
			}
			sb.WriteString(fmt.Sprintf("[%s] %s", authorName, msg.Text))
		}

		sourceURI := fmt.Sprintf("slack://conversation/%s/%s", ch.ID, win[0].TS)
		docID := fmt.Sprintf("slack:conversation:%s:%s", ch.ID, win[0].TS)
		cr.sourceDocs = append(cr.sourceDocs, chunk.SourceDoc{
			ID:        docID,
			Content:   sb.String(),
			Timestamp: win[0].TS,
			Meta: map[string]string{
				"channel":    channelName,
				"source_uri": sourceURI,
			},
		})
	}

	return cr
}

// shuffleSourceDocs randomly samples n items from sourceDocs using Fisher-Yates.
// This ensures diverse channel coverage when --limit is used for testing.
func shuffleSourceDocs(docs []chunk.SourceDoc, n int) []chunk.SourceDoc {
	if n >= len(docs) {
		return docs
	}
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	rng.Shuffle(len(docs), func(i, j int) {
		docs[i], docs[j] = docs[j], docs[i]
	})
	return docs[:n]
}
