package kakao

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/ingest"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// KakaoIngestResult holds counts from a Kakao ingest run.
type KakaoIngestResult struct {
	ChatsFetched    int
	MessagesFetched int
	UsersFetched    int
	NodesUpserted   int
	EdgesUpserted   int
	Errors          int
}

// KakaoIngester reads from KakaoTalk local DBs and inserts into the KG.
// Structured metadata (chat rooms, users) goes directly to KG.
// Message content is chunked → embedded to VDB + NER extracted to KG in parallel.
type KakaoIngester struct {
	client      *KakaoClient
	chatIDs     []string // specific chat rooms to ingest (empty = all)
	limit       int      // message limit (0 = unlimited)
	dryRun      bool
	incremental bool // if true, only fetch messages newer than last watermark
	graphStore  store.GraphStore
}

// NewKakaoIngester creates a new KakaoIngester from resolved auth.
func NewKakaoIngester(userID int64, uuid string, dbFiles []string, chatIDs []string, limit int, dryRun bool) *KakaoIngester {
	return &KakaoIngester{
		client:  NewKakaoClient(userID, uuid, dbFiles),
		chatIDs: chatIDs,
		limit:   limit,
		dryRun:  dryRun,
	}
}

// SetIncremental enables incremental mode with a GraphStore for watermark tracking.
func (ki *KakaoIngester) SetIncremental(gs store.GraphStore) {
	ki.incremental = true
	ki.graphStore = gs
}

// Ingest runs the full Kakao → KG+VDB pipeline.
func (ki *KakaoIngester) Ingest(ctx context.Context, pipeline *ingest.IngestPipeline) (*KakaoIngestResult, error) {
	result := &KakaoIngestResult{}

	// 1. Read all databases
	readerOutput, err := ki.client.ReadDatabases()
	if err != nil {
		return nil, fmt.Errorf("kakao read databases: %w", err)
	}

	// Build user lookup map (userID → nickname)
	userMap := readerOutput.Users
	result.UsersFetched = len(userMap)
	log.Printf("[kakao] Loaded %d users, %d chats, %d messages",
		len(userMap), len(readerOutput.Chats), len(readerOutput.Messages))

	// Build chat room lookup (chatID → KakaoChatRoom)
	chatMap := make(map[string]KakaoChatRoom)
	for _, room := range readerOutput.Chats {
		chatMap[room.ChatID] = room
	}
	result.ChatsFetched = len(chatMap)

	// Filter messages by chatIDs if specified
	messages := ki.filterMessages(readerOutput.Messages, chatMap)
	result.MessagesFetched = len(messages)
	log.Printf("[kakao] After filtering: %d messages", len(messages))

	// Collect structured nodes (chat rooms, users) and source docs for chunking
	var structNodes []model.Node
	var structEdges []model.Edge
	var sourceDocs []chunk.SourceDoc
	userNodesSeen := make(map[string]bool)

	// 2. Chat room nodes (structured metadata)
	for _, room := range chatMap {
		if len(ki.chatIDs) > 0 && !ki.containsChatID(room.ChatID) {
			continue
		}
		structNodes = append(structNodes, MapKakaoChatRoomToNode(room))
	}

	// 3. Process messages
	totalMessages := 0
	for _, msg := range messages {
		// Skip very short messages (reactions, emojis)
		if shouldSkipKakaoMessage(msg) {
			continue
		}

		// Resolve chat room
		room, hasRoom := chatMap[msg.ChatID]
		chatName := fmt.Sprintf("chat-%s", msg.ChatID)
		if hasRoom && room.ChatName != "" {
			chatName = room.ChatName
		}

		// Resolve sender nickname
		senderNickname := userMap[msg.AuthorID]
		if senderNickname == "" {
			senderNickname = fmt.Sprintf("user-%s", msg.AuthorID)
		}

		// User node (deduped)
		if !userNodesSeen[msg.AuthorID] {
			structNodes = append(structNodes, MapKakaoUserToNode(KakaoUser{
				UserID:   msg.AuthorID,
				Nickname: senderNickname,
			}))
			userNodesSeen[msg.AuthorID] = true
		}

		// Build source doc for chunking → VDB+KG pipeline
		sourceURI := fmt.Sprintf("kakao://chat/%s/message/%s", msg.ChatID, msg.LogID)
		sourceDocs = append(sourceDocs, chunk.SourceDoc{
			ID:        kakaoNodeID("message", msg.MessageID),
			Content:   msg.Text,
			Timestamp: strconv.FormatInt(msg.SentAt, 10),
			Meta: map[string]string{
				"channel":    chatName,
				"author":     senderNickname,
				"source_uri": sourceURI,
			},
		})

		// Structured edges: posted_in, authored_by, replies_to
		chatRoomNodeID := kakaoNodeID("chatroom", msg.ChatID)
		authorNodeID := kakaoNodeID("user", msg.AuthorID)
		msgEdges := BuildKakaoMessageEdges(msg, chatRoomNodeID, authorNodeID)
		structEdges = append(structEdges, msgEdges...)

		totalMessages++
	}

	result.MessagesFetched = totalMessages
	log.Printf("[kakao] Generated %d structured nodes, %d edges, %d source docs",
		len(structNodes), len(structEdges), len(sourceDocs))

	// 4. Dry-run check
	if ki.dryRun {
		log.Printf("[kakao] Dry-run mode: skipping DB writes")
		result.NodesUpserted = len(structNodes)
		result.EdgesUpserted = len(structEdges)
		return result, nil
	}

	// 5. Upsert structured metadata directly to KG
	nodesUpserted, edgesUpserted, err := pipeline.UpsertStructuredNodes(ctx, structNodes, structEdges)
	if err != nil {
		log.Printf("[kakao] Error upserting structured nodes: %v", err)
	}
	result.NodesUpserted = nodesUpserted
	result.EdgesUpserted = edgesUpserted
	log.Printf("[kakao] Upserted %d structured nodes, %d edges", nodesUpserted, edgesUpserted)

	// 6. Chunk source docs → VDB + NER pipeline
	if len(sourceDocs) > 0 && pipeline.Chunk != nil {
		chunks, err := pipeline.Chunk.Chunk(ctx, "kakao", sourceDocs)
		if err != nil {
			log.Printf("[kakao] Error chunking source docs: %v", err)
		} else if len(chunks) > 0 {
			vdbCount, nerNodes, nerEdges, err := pipeline.ProcessChunks(ctx, chunks)
			if err != nil {
				log.Printf("[kakao] Error in chunk pipeline: %v", err)
			}
			log.Printf("[kakao] Chunk pipeline: %d VDB, %d NER nodes, %d NER edges",
				vdbCount, nerNodes, nerEdges)
			result.NodesUpserted += nerNodes
			result.EdgesUpserted += nerEdges
		}
	}

	return result, nil
}

// filterMessages filters messages by chatIDs if specified, and applies limit.
func (ki *KakaoIngester) filterMessages(messages []KakaoMessage, chatMap map[string]KakaoChatRoom) []KakaoMessage {
	if len(ki.chatIDs) == 0 && ki.limit == 0 {
		return messages
	}

	chatIDSet := make(map[string]bool)
	for _, id := range ki.chatIDs {
		chatIDSet[id] = true
	}

	var filtered []KakaoMessage
	for _, msg := range messages {
		// Filter by chatID if specified
		if len(ki.chatIDs) > 0 && !chatIDSet[msg.ChatID] {
			continue
		}
		filtered = append(filtered, msg)
	}

	// Apply limit (most recent N messages)
	if ki.limit > 0 && len(filtered) > ki.limit {
		filtered = filtered[len(filtered)-ki.limit:]
	}

	return filtered
}

// containsChatID checks if a chatID is in the filter list.
func (ki *KakaoIngester) containsChatID(chatID string) bool {
	if len(ki.chatIDs) == 0 {
		return true
	}
	for _, id := range ki.chatIDs {
		if id == chatID {
			return true
		}
	}
	return false
}

// shouldSkipKakaoMessage returns true for messages that should be excluded from ingest.
func shouldSkipKakaoMessage(msg KakaoMessage) bool {
	// Skip very short messages (reactions, exclamations, emojis)
	if len(strings.TrimSpace(msg.Text)) <= 1 {
		return true
	}
	return false
}

// Ensure model.Node/Edge types are used (compile-time check)
var _ model.Node
var _ model.Edge
