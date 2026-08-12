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

// --- Direct edges (no conversation nodes) ---

// BuildDirectEdges creates person→channel and person→person edges from a
// conversation window, without creating intermediate conversation nodes.
//
// Edge types:
//   - spoke_in: author → channel (deduped per window)
//   - mentioned: author → mentioned user (deduped per window)
//
// The sourceURI and validFrom are derived from the first message in the window.
func BuildDirectEdges(win []Message, ch Channel, channelNodeID string, userCache map[string]User) []model.Edge {
	var edges []model.Edge
	validFrom := tsToTime(win[0].TS)
	sourceURI := fmt.Sprintf("slack://conversation/%s/%s", ch.ID, win[0].TS)

	// spoke_in — author → channel (deduped per window)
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
		if channelNodeID != "" {
			edges = append(edges, newEdge(
				authorNodeID, channelNodeID, "spoke_in",
				fmt.Sprintf("%s spoke in channel %s", authorName, ch.Name),
				sourceURI, validFrom,
			))
		}
	}

	// mentioned — author → mentioned user (deduped per window)
	mentionSeen := make(map[string]bool)
	for _, msg := range win {
		authorNodeID := nodeID("user", msg.User)
		for _, uid := range parseMentions(msg.Text) {
			key := msg.User + ":" + uid
			if mentionSeen[key] {
				continue
			}
			mentionSeen[key] = true
			mentionedNodeID := nodeID("user", uid)
			edges = append(edges, newEdge(
				authorNodeID, mentionedNodeID, "mentioned",
				fmt.Sprintf("Mentioned user %s", uid),
				sourceURI, validFrom,
			))
		}
	}

	return edges
}

// --- File mapping ---

// MapFileToNode converts a Slack File to a KG Node.
// The alt text (AI-generated description) is used as the node description,
// making the image searchable by content in the KG.
func MapFileToNode(f File) model.Node {
	desc := f.AltText
	if desc == "" {
		desc = f.Title
	}
	if desc == "" {
		desc = f.Name
	}

	// Append message context if available for richer search
	if f.MessageCtx != "" {
		desc = desc + " (context: " + f.MessageCtx + ")"
	}

	entityType := "file"
	if strings.HasPrefix(f.Mimetype, "image/") {
		entityType = "image"
	}

	return model.Node{
		NodeID:      nodeID("file", f.ID),
		Name:        f.Name,
		EntityType:  entityType,
		Description: desc,
		Source:      slackSource,
		Category:    "media",
		Confidence:  slackConfidence,
		Rank:        slackRank,
		CreatedBy:   "slack_image_ingest",
		SourceURI:   fmt.Sprintf("slack://file/%s", f.ID),
	}
}

// MapFileToEdges generates edges for a file:
//   - file → uploaded_in → channel (for each channel the file was shared in)
//   - file → uploaded_by → user (the uploader)
func MapFileToEdges(f File) []model.Edge {
	var edges []model.Edge
	fileNodeID := nodeID("file", f.ID)
	validFrom := tsToTime(fmt.Sprintf("%d", f.Created))
	sourceURI := fmt.Sprintf("slack://file/%s", f.ID)

	// file → uploaded_by → user
	if f.User != "" {
		userNodeID := nodeID("user", f.User)
		edges = append(edges, newEdge(
			fileNodeID, userNodeID, "uploaded_by",
			fmt.Sprintf("File uploaded by %s", f.User),
			sourceURI, validFrom,
		))
	}

	// file → uploaded_in → channel (for each channel)
	for _, chID := range f.Channels {
		chNodeID := nodeID("channel", chID)
		edges = append(edges, newEdge(
			fileNodeID, chNodeID, "uploaded_in",
			fmt.Sprintf("File shared in channel %s", chID),
			sourceURI, validFrom,
		))
	}

	return edges
}
