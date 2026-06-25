package slack

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/hyuncello/kg/internal/model"
)

const (
	slackSource     = "slack"
	slackConfidence = 0.80
	slackRank       = "normal"
	slackCreatedBy  = "slack_ingest"
)

// slackNamespace is the UUID namespace for deterministic Slack entity IDs.
var slackNamespace = uuid.MustParse("6ba7b812-9dad-11d1-80b4-00c04fd430c8")

// nodeID generates a deterministic node ID for a Slack entity.
func nodeID(prefix, slackID string) string {
	return uuid.NewSHA1(slackNamespace, []byte(fmt.Sprintf("slack:%s:%s", prefix, slackID))).String()
}

// edgeID generates a deterministic edge ID for a Slack relation.
func edgeID(srcID, tgtID, relation string) string {
	return uuid.NewSHA1(slackNamespace, []byte(fmt.Sprintf("edge:%s:%s:%s", srcID, relation, tgtID))).String()
}

// mentionRegex matches <@U12345> or <@U12345|username> patterns.
var mentionRegex = regexp.MustCompile(`<@([A-Z][A-Z0-9]+)(?:\|[^>]+)?>`)

// parseMentions extracts user IDs from Slack mention patterns in message text.
func parseMentions(text string) []string {
	matches := mentionRegex.FindAllStringSubmatch(text, -1)
	seen := make(map[string]bool)
	var userIDs []string
	for _, m := range matches {
		id := m[1]
		if !seen[id] {
			seen[id] = true
			userIDs = append(userIDs, id)
		}
	}
	return userIDs
}

// tsToTime converts a Slack TS string (e.g. "1234567890.123456") to Unix epoch seconds string.
func tsToTime(ts string) string {
	parts := strings.SplitN(ts, ".", 2)
	sec, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return ""
	}
	// Slack timestamps are Unix epoch seconds
	return fmt.Sprintf("%d", sec)
}

// MapChannelToNode converts a Channel to a KG Node.
// For DMs, use dm- prefixed name; for regular channels, use the channel name.
func MapChannelToNode(ch Channel) model.Node {
	desc := ch.Name
	chType := "channel"
	sourceURI := fmt.Sprintf("slack://channel/%s", ch.ID)

	if ch.IsIM {
		chType = "dm"
		if desc == "" {
			desc = "dm-" + ch.ID
		}
		sourceURI = fmt.Sprintf("slack://im/%s", ch.ID)
	} else if ch.IsMPIM {
		chType = "mpim"
		if desc == "" {
			desc = "mpim-" + ch.ID
		}
		sourceURI = fmt.Sprintf("slack://mpim/%s", ch.ID)
	}

	prov := map[string]any{
		"slackId":    ch.ID,
		"isChannel":  ch.IsChannel,
		"isPrivate":  ch.IsPrivate,
		"isIM":       ch.IsIM,
		"isMPIM":     ch.IsMPIM,
		"numMembers": ch.NumMembers,
	}
	if ch.User != "" {
		prov["dmUser"] = ch.User
	}
	provJSON, _ := json.Marshal(prov)

	return model.Node{
		NodeID:      nodeID("channel", ch.ID),
		Name:        ch.Name,
		EntityType:  chType,
		Description: desc,
		Source:      slackSource,
		Category:    "",
		Confidence:  slackConfidence,
		Rank:        slackRank,
		CreatedBy:   slackCreatedBy,
		SourceURI:   sourceURI,
		ValidFrom:   "",
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{},
		MergeCount:  0,
	}
}

// MapUserToNode converts a User to a KG Node.
// Bot/app users are classified as "artifact" instead of "person".
func MapUserToNode(u User) model.Node {
	desc := u.RealName
	if desc == "" {
		desc = u.DisplayName
	}
	if desc == "" {
		desc = u.Profile.DisplayName24
	}
	if desc == "" {
		desc = u.Name
	}

	// Bots and apps are artifacts, not persons
	entityType := "person"
	if u.IsBot {
		entityType = "artifact"
	}

	prov := map[string]any{
		"slackId":     u.ID,
		"name":        u.Name,
		"realName":    u.RealName,
		"displayName": u.DisplayName,
		"isBot":       u.IsBot,
	}
	provJSON, _ := json.Marshal(prov)

	aliases := []string{u.Name}
	if u.RealName != "" {
		aliases = append(aliases, u.RealName)
	}
	if u.DisplayName != "" {
		aliases = append(aliases, u.DisplayName)
	}

	return model.Node{
		NodeID:      nodeID("user", u.ID),
		Name:        desc,
		EntityType:  entityType,
		Description: desc,
		Source:      slackSource,
		Category:    "",
		Confidence:  slackConfidence,
		Rank:        slackRank,
		CreatedBy:   slackCreatedBy,
		SourceURI:   fmt.Sprintf("slack://user/%s", u.ID),
		ValidFrom:   "",
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     aliases,
		MergeCount:  0,
	}
}

// MapMessageToNode converts a Message to a KG Node.
// channelName is used in the description for context.
func MapMessageToNode(msg Message, channelName string) model.Node {
	// Determine entity type
	entityType := "message"
	if msg.SubType == "bot_message" {
		entityType = "bot_message"
	}

	// Build description: [channelName] userName — text (first 100 chars)
	userName := msg.UserName
	if userName == "" {
		userName = msg.User
	}
	textPreview := msg.Text
	if len([]rune(textPreview)) > 100 {
		// Truncate by rune count (not bytes) to avoid breaking multi-byte UTF-8 chars
		textPreview = string([]rune(textPreview)[:100]) + "..."
	}
	desc := fmt.Sprintf("[%s] %s — %s", channelName, userName, textPreview)

	// Source URI
	sourceURI := fmt.Sprintf("slack://message/%s/%s", msg.Channel, msg.TS)

	// Provenance
	prov := map[string]any{
		"slackId":     msg.TS,
		"channel":     msg.Channel,
		"channelName": channelName,
		"timestamp":   msg.TS,
		"author":      msg.User,
		"subtype":     msg.SubType,
	}
	provJSON, _ := json.Marshal(prov)

	// ValidFrom from timestamp
	validFrom := tsToTime(msg.TS)

	return model.Node{
		NodeID:      nodeID("message", msg.Channel+":"+msg.TS),
		Name:        userName,
		EntityType:  entityType,
		Description: desc,
		Source:      slackSource,
		Category:    "",
		Confidence:  slackConfidence,
		Rank:        slackRank,
		CreatedBy:   slackCreatedBy,
		SourceURI:   sourceURI,
		ValidFrom:   validFrom,
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{},
		MergeCount:  0,
	}
}

// --- Edge builders ---

// newEdge creates a base Slack edge with common fields.
func newEdge(srcID, tgtID, relation, description, sourceURI, validFrom string) model.Edge {
	return model.Edge{
		EdgeID:            edgeID(srcID, tgtID, relation),
		SourceID:          srcID,
		TargetID:          tgtID,
		Relation:          relation,
		Description:       description,
		Weight:            1.0,
		Source:            slackSource,
		Category:          "",
		Confidence:        slackConfidence,
		Rank:              slackRank,
		CreatedBy:         slackCreatedBy,
		SourceURI:         sourceURI,
		ValidFrom:         validFrom,
		ValidTo:           "",
		Provenance:        "{}",
		ConflictResolution: "",
		Competing:         "",
	}
}

// BuildMessageEdges creates all edges for a given Slack message.
// channelNodeID: the deterministic node ID of the channel
// authorNodeID: the deterministic node ID of the author user (empty string if unknown)
func BuildMessageEdges(msg Message, channelNodeID, authorNodeID string) []model.Edge {
	var edges []model.Edge
	msgNodeID := nodeID("message", msg.Channel+":"+msg.TS)
	validFrom := tsToTime(msg.TS)
	sourceURI := fmt.Sprintf("slack://message/%s/%s", msg.Channel, msg.TS)

	// posted_in — message → channel (weight=1.0)
	if channelNodeID != "" {
		e := newEdge(msgNodeID, channelNodeID, "posted_in",
			fmt.Sprintf("Message posted in channel %s", msg.Channel),
			sourceURI, validFrom)
		e.Weight = 1.0
		edges = append(edges, e)
	}

	// authored_by — message → user (weight=1.0)
	if authorNodeID != "" {
		e := newEdge(msgNodeID, authorNodeID, "authored_by",
			fmt.Sprintf("Message authored by %s", msg.User),
			sourceURI, validFrom)
		e.Weight = 1.0
		edges = append(edges, e)
	}

	// replies_to — message → parent message (weight=0.8)
	// Only if thread_ts is present and ts != thread_ts
	if msg.ThreadTS != "" && msg.TS != msg.ThreadTS {
		parentMsgNodeID := nodeID("message", msg.Channel+":"+msg.ThreadTS)
		e := newEdge(msgNodeID, parentMsgNodeID, "replies_to",
			fmt.Sprintf("Reply to thread %s", msg.ThreadTS),
			sourceURI, validFrom)
		e.Weight = 0.8
		edges = append(edges, e)
	}

	// mentions — message → mentioned user (weight=0.5)
	mentionedUserIDs := parseMentions(msg.Text)
	for _, userID := range mentionedUserIDs {
		mentionedNodeID := nodeID("user", userID)
		e := newEdge(msgNodeID, mentionedNodeID, "mentions",
			fmt.Sprintf("Message mentions user %s", userID),
			sourceURI, validFrom)
		e.Weight = 0.5
		edges = append(edges, e)
	}

	return edges
}

// BuildChannelEdges creates edges for a channel (channel → member).
// memberIDs: list of user IDs belonging to the channel.
func BuildChannelEdges(ch Channel, memberIDs []string) []model.Edge {
	var edges []model.Edge
	channelNodeID := nodeID("channel", ch.ID)

	for _, uid := range memberIDs {
		userNodeID := nodeID("user", uid)
		edges = append(edges, newEdge(
			channelNodeID, userNodeID, "has_member",
			fmt.Sprintf("Channel %s has member %s", ch.Name, uid),
			fmt.Sprintf("slack://channel/%s", ch.ID),
			"",
		))
	}

	return edges
}

// --- Conversation (window) node + edges ---

// MapConversationToNode converts a conversation window to a KG Node.
// win is the slice of messages in the window, ch is the channel, channelName is the display name.
func MapConversationToNode(win []Message, ch Channel, channelName string, windowIndex int) model.Node {
	firstTS := win[0].TS
	lastTS := win[len(win)-1].TS
	nodeID := nodeID("conversation", ch.ID+":"+firstTS)

	// Collect unique authors
	authors := make(map[string]bool)
	for _, msg := range win {
		if msg.User != "" {
			authors[msg.User] = true
		}
	}

	startTime := tsToTime(firstTS)
	endTime := tsToTime(lastTS)

	desc := fmt.Sprintf("[%s] 대화 (메시지 %d건, 참여자 %d명, %s~%s)",
		channelName, len(win), len(authors), startTime, endTime)

	sourceURI := fmt.Sprintf("slack://conversation/%s/%s", ch.ID, firstTS)

	prov := map[string]any{
		"channel":      ch.ID,
		"channelName":  channelName,
		"firstTS":      firstTS,
		"lastTS":       lastTS,
		"messageCount": len(win),
		"authorCount":  len(authors),
		"windowIndex":  windowIndex,
	}
	provJSON, _ := json.Marshal(prov)

	return model.Node{
		NodeID:      nodeID,
		Name:        channelName,
		EntityType:  "conversation",
		Description: desc,
		Source:      slackSource,
		Category:    "",
		Confidence:  slackConfidence,
		Rank:        slackRank,
		CreatedBy:   slackCreatedBy,
		SourceURI:   sourceURI,
		ValidFrom:   startTime,
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{},
		MergeCount:  0,
	}
}

// BuildConversationEdges creates edges for a conversation window.
func BuildConversationEdges(win []Message, ch Channel, channelNodeID string, userCache map[string]User) []model.Edge {
	var edges []model.Edge
	convNodeID := nodeID("conversation", ch.ID+":"+win[0].TS)
	validFrom := tsToTime(win[0].TS)
	sourceURI := fmt.Sprintf("slack://conversation/%s/%s", ch.ID, win[0].TS)

	// posted_in — conversation → channel
	if channelNodeID != "" {
		edges = append(edges, newEdge(
			convNodeID, channelNodeID, "posted_in",
			fmt.Sprintf("Conversation in channel %s", ch.Name),
			sourceURI, validFrom,
		))
	}

	// authored_by — conversation → each unique author
	authorsSeen := make(map[string]bool)
	for _, msg := range win {
		if msg.User == "" || authorsSeen[msg.User] {
			continue
		}
		authorsSeen[msg.User] = true
		authorNodeID := nodeID("user", msg.User)
		authorName := msg.User
		if user, ok := userCache[msg.User]; ok {
			authorName = user.RealName
			if authorName == "" {
				authorName = user.Name
			}
		}
		edges = append(edges, newEdge(
			convNodeID, authorNodeID, "authored_by",
			fmt.Sprintf("Conversation authored by %s", authorName),
			sourceURI, validFrom,
		))
	}

	// mentions — conversation → mentioned users (deduped)
	mentionedSeen := make(map[string]bool)
	for _, msg := range win {
		for _, uid := range parseMentions(msg.Text) {
			if mentionedSeen[uid] {
				continue
			}
			mentionedSeen[uid] = true
			mentionedNodeID := nodeID("user", uid)
			edges = append(edges, newEdge(
				convNodeID, mentionedNodeID, "mentions",
				fmt.Sprintf("Conversation mentions user %s", uid),
				sourceURI, validFrom,
			))
		}
	}

	return edges
}
