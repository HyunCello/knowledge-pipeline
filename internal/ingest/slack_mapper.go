package ingest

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

// slackNodeID generates a deterministic node ID for a Slack entity.
func slackNodeID(prefix, slackID string) string {
	return uuid.NewSHA1(slackNamespace, []byte(fmt.Sprintf("slack:%s:%s", prefix, slackID))).String()
}

// slackEdgeID generates a deterministic edge ID for a Slack relation.
func slackEdgeID(srcID, tgtID, relation string) string {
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

// slackTSToTime converts a Slack TS string (e.g. "1234567890.123456") to Unix epoch seconds string.
func slackTSToTime(ts string) string {
	parts := strings.SplitN(ts, ".", 2)
	sec, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return ""
	}
	// Slack timestamps are Unix epoch seconds
	return fmt.Sprintf("%d", sec)
}

// MapSlackChannelToNode converts a SlackChannel to a KG Node.
// For DMs, use dm- prefixed name; for regular channels, use the channel name.
func MapSlackChannelToNode(ch SlackChannel) model.Node {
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
		NodeID:      slackNodeID("channel", ch.ID),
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

// MapSlackUserToNode converts a SlackUser to a KG Node.
// Bot/app users are classified as "artifact" instead of "person".
func MapSlackUserToNode(u SlackUser) model.Node {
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
		NodeID:      slackNodeID("user", u.ID),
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

// MapSlackMessageToNode converts a SlackMessage to a KG Node.
// channelName is used in the description for context.
func MapSlackMessageToNode(msg SlackMessage, channelName string) model.Node {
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
	validFrom := slackTSToTime(msg.TS)

	return model.Node{
		NodeID:      slackNodeID("message", msg.Channel+":"+msg.TS),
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

// slackNewEdge creates a base Slack edge with common fields.
func slackNewEdge(srcID, tgtID, relation, description, sourceURI, validFrom string) model.Edge {
	return model.Edge{
		EdgeID:            slackEdgeID(srcID, tgtID, relation),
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

// BuildSlackMessageEdges creates all edges for a given Slack message.
// channelNodeID: the deterministic node ID of the channel
// authorNodeID: the deterministic node ID of the author user (empty string if unknown)
func BuildSlackMessageEdges(msg SlackMessage, channelNodeID, authorNodeID string) []model.Edge {
	var edges []model.Edge
	msgNodeID := slackNodeID("message", msg.Channel+":"+msg.TS)
	validFrom := slackTSToTime(msg.TS)
	sourceURI := fmt.Sprintf("slack://message/%s/%s", msg.Channel, msg.TS)

	// posted_in — message → channel (weight=1.0)
	if channelNodeID != "" {
		e := slackNewEdge(msgNodeID, channelNodeID, "posted_in",
			fmt.Sprintf("Message posted in channel %s", msg.Channel),
			sourceURI, validFrom)
		e.Weight = 1.0
		edges = append(edges, e)
	}

	// authored_by — message → user (weight=1.0)
	if authorNodeID != "" {
		e := slackNewEdge(msgNodeID, authorNodeID, "authored_by",
			fmt.Sprintf("Message authored by %s", msg.User),
			sourceURI, validFrom)
		e.Weight = 1.0
		edges = append(edges, e)
	}

	// replies_to — message → parent message (weight=0.8)
	// Only if thread_ts is present and ts != thread_ts
	if msg.ThreadTS != "" && msg.TS != msg.ThreadTS {
		parentMsgNodeID := slackNodeID("message", msg.Channel+":"+msg.ThreadTS)
		e := slackNewEdge(msgNodeID, parentMsgNodeID, "replies_to",
			fmt.Sprintf("Reply to thread %s", msg.ThreadTS),
			sourceURI, validFrom)
		e.Weight = 0.8
		edges = append(edges, e)
	}

	// mentions — message → mentioned user (weight=0.5)
	mentionedUserIDs := parseMentions(msg.Text)
	for _, userID := range mentionedUserIDs {
		mentionedNodeID := slackNodeID("user", userID)
		e := slackNewEdge(msgNodeID, mentionedNodeID, "mentions",
			fmt.Sprintf("Message mentions user %s", userID),
			sourceURI, validFrom)
		e.Weight = 0.5
		edges = append(edges, e)
	}

	return edges
}

// BuildSlackChannelEdges creates edges for a channel (channel → member).
// memberIDs: list of user IDs belonging to the channel.
func BuildSlackChannelEdges(ch SlackChannel, memberIDs []string) []model.Edge {
	var edges []model.Edge
	channelNodeID := slackNodeID("channel", ch.ID)

	for _, uid := range memberIDs {
		userNodeID := slackNodeID("user", uid)
		edges = append(edges, slackNewEdge(
			channelNodeID, userNodeID, "has_member",
			fmt.Sprintf("Channel %s has member %s", ch.Name, uid),
			fmt.Sprintf("slack://channel/%s", ch.ID),
			"",
		))
	}

	return edges
}

// --- Conversation (window) node + edges ---

// MapSlackConversationToNode converts a conversation window to a KG Node.
// win is the slice of messages in the window, ch is the channel, channelName is the display name.
func MapSlackConversationToNode(win []SlackMessage, ch SlackChannel, channelName string, windowIndex int) model.Node {
	firstTS := win[0].TS
	lastTS := win[len(win)-1].TS
	nodeID := slackNodeID("conversation", ch.ID+":"+firstTS)

	// Collect unique authors
	authors := make(map[string]bool)
	for _, msg := range win {
		if msg.User != "" {
			authors[msg.User] = true
		}
	}

	startTime := slackTSToTime(firstTS)
	endTime := slackTSToTime(lastTS)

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

// BuildSlackConversationEdges creates edges for a conversation window.
func BuildSlackConversationEdges(win []SlackMessage, ch SlackChannel, channelNodeID string, userCache map[string]SlackUser) []model.Edge {
	var edges []model.Edge
	convNodeID := slackNodeID("conversation", ch.ID+":"+win[0].TS)
	validFrom := slackTSToTime(win[0].TS)
	sourceURI := fmt.Sprintf("slack://conversation/%s/%s", ch.ID, win[0].TS)

	// posted_in — conversation → channel
	if channelNodeID != "" {
		edges = append(edges, slackNewEdge(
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
		authorNodeID := slackNodeID("user", msg.User)
		authorName := msg.User
		if user, ok := userCache[msg.User]; ok {
			authorName = user.RealName
			if authorName == "" {
				authorName = user.Name
			}
		}
		edges = append(edges, slackNewEdge(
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
			mentionedNodeID := slackNodeID("user", uid)
			edges = append(edges, slackNewEdge(
				convNodeID, mentionedNodeID, "mentions",
				fmt.Sprintf("Conversation mentions user %s", uid),
				sourceURI, validFrom,
			))
		}
	}

	return edges
}
