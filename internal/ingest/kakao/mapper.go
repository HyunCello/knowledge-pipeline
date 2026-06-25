package kakao

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/google/uuid"
	"github.com/hyuncello/kg/internal/model"
)

const (
	kakaoSource     = "kakao"
	kakaoConfidence = 0.80
	kakaoRank       = "normal"
	kakaoCreatedBy  = "kakao_ingest"
)

// kakaoNamespace is the UUID namespace for deterministic Kakao entity IDs.
var kakaoNamespace = uuid.MustParse("7ba7b812-9dad-11d1-80b4-00c04fd430c9")

// kakaoNodeID generates a deterministic node ID for a Kakao entity.
func kakaoNodeID(prefix, kakaoID string) string {
	return uuid.NewSHA1(kakaoNamespace, []byte(fmt.Sprintf("kakao:%s:%s", prefix, kakaoID))).String()
}

// kakaoEdgeID generates a deterministic edge ID for a Kakao relation.
func kakaoEdgeID(srcID, tgtID, relation string) string {
	return uuid.NewSHA1(kakaoNamespace, []byte(fmt.Sprintf("edge:%s:%s:%s", srcID, relation, tgtID))).String()
}

// MapKakaoChatRoomToNode converts a KakaoChatRoom to a KG Node.
func MapKakaoChatRoomToNode(room KakaoChatRoom) model.Node {
	desc := room.ChatName
	if desc == "" {
		desc = fmt.Sprintf("chat-%s", room.ChatID)
	}

	prov := map[string]any{
		"kakaoChatId": room.ChatID,
		"chatType":    room.ChatType,
	}
	provJSON, _ := json.Marshal(prov)

	return model.Node{
		NodeID:      kakaoNodeID("chatroom", room.ChatID),
		Name:        room.ChatName,
		EntityType:  room.ChatType, // "direct" or "group"
		Description: desc,
		Source:      kakaoSource,
		Category:    "",
		Confidence:  kakaoConfidence,
		Rank:        kakaoRank,
		CreatedBy:   kakaoCreatedBy,
		SourceURI:   fmt.Sprintf("kakao://chat/%s", room.ChatID),
		ValidFrom:   "",
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{},
		MergeCount:  0,
	}
}

// MapKakaoUserToNode converts a KakaoUser to a KG Node.
func MapKakaoUserToNode(user KakaoUser) model.Node {
	prov := map[string]any{
		"kakaoUserId": user.UserID,
		"nickname":    user.Nickname,
	}
	provJSON, _ := json.Marshal(prov)

	aliases := []string{}
	if user.Nickname != "" {
		aliases = append(aliases, user.Nickname)
	}

	return model.Node{
		NodeID:      kakaoNodeID("user", user.UserID),
		Name:        user.Nickname,
		EntityType:  "person",
		Description: user.Nickname,
		Source:      kakaoSource,
		Category:    "",
		Confidence:  kakaoConfidence,
		Rank:        kakaoRank,
		CreatedBy:   kakaoCreatedBy,
		SourceURI:   fmt.Sprintf("kakao://user/%s", user.UserID),
		ValidFrom:   "",
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     aliases,
		MergeCount:  0,
	}
}

// MapKakaoMessageToNode converts a KakaoMessage to a KG Node.
// chatName and senderNickname are used in the description for context.
func MapKakaoMessageToNode(msg KakaoMessage, chatName, senderNickname string) model.Node {
	// Build description: [chatName] senderNickname — text (first 100 chars)
	textPreview := msg.Text
	if len([]rune(textPreview)) > 100 {
		textPreview = string([]rune(textPreview)[:100]) + "..."
	}
	desc := fmt.Sprintf("[%s] %s — %s", chatName, senderNickname, textPreview)

	sourceURI := fmt.Sprintf("kakao://chat/%s/message/%s", msg.ChatID, msg.LogID)

	prov := map[string]any{
		"kakaoChatId":  msg.ChatID,
		"kakaoLogId":   msg.LogID,
		"messageId":    msg.MessageID,
		"chatName":     chatName,
		"authorId":     msg.AuthorID,
		"senderName":   senderNickname,
		"messageType":  msg.MessageType,
		"timestamp":    msg.SentAt,
	}
	provJSON, _ := json.Marshal(prov)

	validFrom := strconv.FormatInt(msg.SentAt, 10)

	return model.Node{
		NodeID:      kakaoNodeID("message", msg.MessageID),
		Name:        senderNickname,
		EntityType:  "message",
		Description: desc,
		Source:      kakaoSource,
		Category:    "",
		Confidence:  kakaoConfidence,
		Rank:        kakaoRank,
		CreatedBy:   kakaoCreatedBy,
		SourceURI:   sourceURI,
		ValidFrom:   validFrom,
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{},
		MergeCount:  0,
	}
}

// --- Edge builders ---

// kakaoNewEdge creates a base Kakao edge with common fields.
func kakaoNewEdge(srcID, tgtID, relation, description, sourceURI, validFrom string) model.Edge {
	return model.Edge{
		EdgeID:             kakaoEdgeID(srcID, tgtID, relation),
		SourceID:           srcID,
		TargetID:           tgtID,
		Relation:           relation,
		Description:        description,
		Weight:             1.0,
		Source:             kakaoSource,
		Category:           "",
		Confidence:         kakaoConfidence,
		Rank:               kakaoRank,
		CreatedBy:          kakaoCreatedBy,
		SourceURI:          sourceURI,
		ValidFrom:          validFrom,
		ValidTo:            "",
		Provenance:         "{}",
		ConflictResolution: "",
		Competing:          "",
	}
}

// BuildKakaoMessageEdges creates all edges for a given Kakao message.
// chatRoomNodeID: the deterministic node ID of the chat room
// authorNodeID: the deterministic node ID of the author user (empty string if unknown)
func BuildKakaoMessageEdges(msg KakaoMessage, chatRoomNodeID, authorNodeID string) []model.Edge {
	var edges []model.Edge
	msgNodeID := kakaoNodeID("message", msg.MessageID)
	validFrom := strconv.FormatInt(msg.SentAt, 10)
	sourceURI := fmt.Sprintf("kakao://chat/%s/message/%s", msg.ChatID, msg.LogID)

	// posted_in — message → chat room (weight=1.0)
	if chatRoomNodeID != "" {
		e := kakaoNewEdge(msgNodeID, chatRoomNodeID, "posted_in",
			fmt.Sprintf("Message posted in chat %s", msg.ChatID),
			sourceURI, validFrom)
		e.Weight = 1.0
		edges = append(edges, e)
	}

	// authored_by — message → user (weight=1.0)
	if authorNodeID != "" {
		e := kakaoNewEdge(msgNodeID, authorNodeID, "authored_by",
			fmt.Sprintf("Message authored by %s", msg.AuthorID),
			sourceURI, validFrom)
		e.Weight = 1.0
		edges = append(edges, e)
	}

	// replies_to — message → parent message (weight=0.8)
	if msg.ReplyToMessageID != "" {
		parentMsgNodeID := kakaoNodeID("message", msg.ReplyToMessageID)
		e := kakaoNewEdge(msgNodeID, parentMsgNodeID, "replies_to",
			fmt.Sprintf("Reply to message %s", msg.ReplyToMessageID),
			sourceURI, validFrom)
		e.Weight = 0.8
		edges = append(edges, e)
	}

	return edges
}
