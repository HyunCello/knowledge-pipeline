package ingest

import (
	"encoding/json"
	"testing"

	"github.com/hyuncello/kg/internal/model"
)

func TestMapSlackChannelToNode(t *testing.T) {
	ch := SlackChannel{
		ID:         "C12345",
		Name:       "general",
		IsChannel:  true,
		IsPrivate:  false,
		NumMembers: 42,
	}

	node := MapSlackChannelToNode(ch)

	if node.EntityType != "channel" {
		t.Errorf("expected entity_type 'channel', got %q", node.EntityType)
	}
	if node.Description != "general" {
		t.Errorf("expected description 'general', got %q", node.Description)
	}
	if node.Source != "slack" {
		t.Errorf("expected source 'slack', got %q", node.Source)
	}
	if node.Confidence != 0.80 {
		t.Errorf("expected confidence 0.80, got %f", node.Confidence)
	}
	if node.CreatedBy != "slack_ingest" {
		t.Errorf("expected created_by 'slack_ingest', got %q", node.CreatedBy)
	}
	if node.SourceURI != "slack://channel/C12345" {
		t.Errorf("expected source_uri 'slack://channel/C12345', got %q", node.SourceURI)
	}

	// Verify provenance
	var prov map[string]any
	if err := json.Unmarshal([]byte(node.Provenance), &prov); err != nil {
		t.Fatalf("parse provenance: %v", err)
	}
	if prov["slackId"] != "C12345" {
		t.Errorf("expected provenance slackId 'C12345', got %v", prov["slackId"])
	}

	// Verify deterministic ID
	node2 := MapSlackChannelToNode(ch)
	if node.NodeID != node2.NodeID {
		t.Errorf("channel node IDs not deterministic: %s != %s", node.NodeID, node2.NodeID)
	}
}

func TestMapSlackUserToNode(t *testing.T) {
	u := SlackUser{
		ID:          "U111",
		Name:        "alice",
		RealName:    "Alice Smith",
		DisplayName: "Alice S",
		IsBot:       false,
		Deleted:     false,
		Profile:     SlackUserProfile{DisplayName24: "Alice S"},
	}

	node := MapSlackUserToNode(u)

	if node.EntityType != "person" {
		t.Errorf("expected entity_type 'person', got %q", node.EntityType)
	}
	// RealName takes priority
	if node.Description != "Alice Smith" {
		t.Errorf("expected description 'Alice Smith', got %q", node.Description)
	}
	if node.Source != "slack" {
		t.Errorf("expected source 'slack', got %q", node.Source)
	}
	if node.SourceURI != "slack://user/U111" {
		t.Errorf("expected source_uri 'slack://user/U111', got %q", node.SourceURI)
	}

	// Verify aliases: should include name + realName + displayName
	if len(node.Aliases) < 2 {
		t.Errorf("expected at least 2 aliases, got %d", len(node.Aliases))
	}
	foundName := false
	for _, a := range node.Aliases {
		if a == "alice" {
			foundName = true
		}
	}
	if !foundName {
		t.Error("expected alias 'alice' in aliases")
	}

	// Verify provenance
	var prov map[string]any
	if err := json.Unmarshal([]byte(node.Provenance), &prov); err != nil {
		t.Fatalf("parse provenance: %v", err)
	}
	if prov["slackId"] != "U111" {
		t.Errorf("expected provenance slackId 'U111', got %v", prov["slackId"])
	}
}

func TestMapSlackUserToNode_FallbackDescription(t *testing.T) {
	// When RealName is empty, use DisplayName
	u := SlackUser{
		ID:          "U222",
		Name:        "bob",
		RealName:    "",
		DisplayName: "Bobby",
	}

	node := MapSlackUserToNode(u)
	if node.Description != "Bobby" {
		t.Errorf("expected fallback to DisplayName 'Bobby', got %q", node.Description)
	}
}

func TestMapSlackUserToNode_FallbackToName(t *testing.T) {
	// When all display names are empty, use Name
	u := SlackUser{
		ID:          "U333",
		Name:        "charlie",
		RealName:    "",
		DisplayName: "",
		Profile:     SlackUserProfile{},
	}

	node := MapSlackUserToNode(u)
	if node.Description != "charlie" {
		t.Errorf("expected fallback to Name 'charlie', got %q", node.Description)
	}
}

func TestMapSlackMessageToNode(t *testing.T) {
	msg := SlackMessage{
		Type:    "message",
		User:    "U111",
		Text:    "Hello from Slack!",
		TS:      "1234567890.123456",
		Channel:  "C12345",
	}

	node := MapSlackMessageToNode(msg, "general")

	if node.EntityType != "message" {
		t.Errorf("expected entity_type 'message', got %q", node.EntityType)
	}
	// Description format: [channelName] userName — text
	if node.Description != "[general] U111 — Hello from Slack!" {
		t.Errorf("unexpected description: %q", node.Description)
	}
	if node.Source != "slack" {
		t.Errorf("expected source 'slack', got %q", node.Source)
	}
	if node.SourceURI != "slack://message/C12345/1234567890.123456" {
		t.Errorf("expected source_uri 'slack://message/C12345/1234567890.123456', got %q", node.SourceURI)
	}
	// ValidFrom should be derived from TS
	if node.ValidFrom != "1234567890" {
		t.Errorf("expected valid_from '1234567890', got %q", node.ValidFrom)
	}

	// Verify provenance
	var prov map[string]any
	if err := json.Unmarshal([]byte(node.Provenance), &prov); err != nil {
		t.Fatalf("parse provenance: %v", err)
	}
	if prov["author"] != "U111" {
		t.Errorf("expected provenance author 'U111', got %v", prov["author"])
	}
	if prov["channelName"] != "general" {
		t.Errorf("expected provenance channelName 'general', got %v", prov["channelName"])
	}
}

func TestMapSlackMessageToNode_BotMessage(t *testing.T) {
	msg := SlackMessage{
		Type:     "message",
		SubType:  "bot_message",
		BotID:    "B111",
		UserName: "helperbot",
		Text:     "Automated message",
		TS:       "1234567890.999999",
		Channel:   "C12345",
	}

	node := MapSlackMessageToNode(msg, "general")

	if node.EntityType != "bot_message" {
		t.Errorf("expected entity_type 'bot_message', got %q", node.EntityType)
	}
	// Bot messages use UserName in description
	if node.Description != "[general] helperbot — Automated message" {
		t.Errorf("unexpected bot message description: %q", node.Description)
	}
}

func TestMapSlackMessageToNode_LongText(t *testing.T) {
	longText := ""
	for i := 0; i < 20; i++ {
		longText += "abcdefghijklmnopqrstuvwxyz"
	}

	msg := SlackMessage{
		Type:    "message",
		User:    "U111",
		Text:    longText,
		TS:      "1234567890.123456",
		Channel:  "C12345",
	}

	node := MapSlackMessageToNode(msg, "general")

	// Description should be truncated to 100 chars + "..."
	if len(node.Description) > 100+50 { // account for prefix
		t.Errorf("description should be truncated, got length %d: %q", len(node.Description), node.Description)
	}
}

func TestMapSlackMessageToNode_TypeAssertion(t *testing.T) {
	msg := SlackMessage{
		Type:    "message",
		User:    "U111",
		Text:    "test",
		TS:      "1234567890.000000",
		Channel:  "C000",
	}

	node := MapSlackMessageToNode(msg, "test")
	_ = model.Node(node) // compile-time type check
}

func TestBuildSlackMessageEdges(t *testing.T) {
	msg := SlackMessage{
		Type:     "message",
		User:     "U111",
		Text:     "Hello <@U222> and <@U333|bob>!",
		TS:       "1234567890.123456",
		Channel:   "C12345",
		ThreadTS: "1234567880.000000", // thread reply
	}

	channelNodeID := slackNodeID("channel", "C12345")
	authorNodeID := slackNodeID("user", "U111")

	edges := BuildSlackMessageEdges(msg, channelNodeID, authorNodeID)

	// Expected edges: posted_in, authored_by, replies_to, mentions(U222), mentions(U333) = 5
	if len(edges) != 5 {
		t.Fatalf("expected 5 edges, got %d", len(edges))
	}

	relations := map[string]int{}
	for _, e := range edges {
		relations[e.Relation]++
	}

	if relations["posted_in"] != 1 {
		t.Errorf("expected 1 posted_in edge, got %d", relations["posted_in"])
	}
	if relations["authored_by"] != 1 {
		t.Errorf("expected 1 authored_by edge, got %d", relations["authored_by"])
	}
	if relations["replies_to"] != 1 {
		t.Errorf("expected 1 replies_to edge, got %d", relations["replies_to"])
	}
	if relations["mentions"] != 2 {
		t.Errorf("expected 2 mentions edges, got %d", relations["mentions"])
	}

	// Verify edge weights
	for _, e := range edges {
		switch e.Relation {
		case "posted_in":
			if e.Weight != 1.0 {
				t.Errorf("posted_in weight should be 1.0, got %f", e.Weight)
			}
		case "authored_by":
			if e.Weight != 1.0 {
				t.Errorf("authored_by weight should be 1.0, got %f", e.Weight)
			}
		case "replies_to":
			if e.Weight != 0.8 {
				t.Errorf("replies_to weight should be 0.8, got %f", e.Weight)
			}
		case "mentions":
			if e.Weight != 0.5 {
				t.Errorf("mentions weight should be 0.5, got %f", e.Weight)
			}
		}
	}

	// Verify edge source
	for _, e := range edges {
		if e.Source != "slack" {
			t.Errorf("edge source should be 'slack', got %q", e.Source)
		}
		if e.CreatedBy != "slack_ingest" {
			t.Errorf("edge created_by should be 'slack_ingest', got %q", e.CreatedBy)
		}
	}
}

func TestBuildSlackMessageEdges_NoThread(t *testing.T) {
	msg := SlackMessage{
		Type:   "message",
		User:   "U111",
		Text:   "Just a regular message",
		TS:     "1234567890.123456",
		Channel: "C12345",
	}

	channelNodeID := slackNodeID("channel", "C12345")
	authorNodeID := slackNodeID("user", "U111")

	edges := BuildSlackMessageEdges(msg, channelNodeID, authorNodeID)

	// Expected: posted_in + authored_by = 2 (no replies_to, no mentions)
	if len(edges) != 2 {
		t.Fatalf("expected 2 edges, got %d", len(edges))
	}

	relations := map[string]bool{}
	for _, e := range edges {
		relations[e.Relation] = true
	}
	if !relations["posted_in"] {
		t.Error("missing posted_in edge")
	}
	if !relations["authored_by"] {
		t.Error("missing authored_by edge")
	}
}

func TestBuildSlackMessageEdges_NoAuthor(t *testing.T) {
	msg := SlackMessage{
		Type:   "message",
		Text:   "Bot message without user",
		TS:     "1234567890.123456",
		Channel: "C12345",
	}

	channelNodeID := slackNodeID("channel", "C12345")

	edges := BuildSlackMessageEdges(msg, channelNodeID, "")

	// Expected: posted_in only (no authored_by since authorNodeID is empty)
	if len(edges) != 1 {
		t.Fatalf("expected 1 edge (posted_in), got %d", len(edges))
	}
	if edges[0].Relation != "posted_in" {
		t.Errorf("expected posted_in, got %q", edges[0].Relation)
	}
}

func TestBuildSlackMessageEdges_SelfThread(t *testing.T) {
	// Parent message: ThreadTS == TS (not a reply)
	msg := SlackMessage{
		Type:     "message",
		User:     "U111",
		Text:     "Starting a thread",
		TS:       "1234567890.123456",
		ThreadTS: "1234567890.123456", // same as TS
		Channel:   "C12345",
	}

	channelNodeID := slackNodeID("channel", "C12345")
	authorNodeID := slackNodeID("user", "U111")

	edges := BuildSlackMessageEdges(msg, channelNodeID, authorNodeID)

	// No replies_to edge because TS == ThreadTS
	for _, e := range edges {
		if e.Relation == "replies_to" {
			t.Error("should not have replies_to edge when TS == ThreadTS")
		}
	}
}

func TestParseMentions(t *testing.T) {
	tests := []struct {
		name     string
		text     string
		expected []string
	}{
		{
			name:     "single mention",
			text:     "Hello <@U12345>",
			expected: []string{"U12345"},
		},
		{
			name:     "mention with username",
			text:     "Hey <@U67890|alice>",
			expected: []string{"U67890"},
		},
		{
			name:     "multiple mentions",
			text:     "<@U111> and <@U222|bob> and <@U333>",
			expected: []string{"U111", "U222", "U333"},
		},
		{
			name:     "duplicate mentions deduped",
			text:     "<@U111> mentioned <@U111> again",
			expected: []string{"U111"},
		},
		{
			name:     "no mentions",
			text:     "Just a regular message",
			expected: nil,
		},
		{
			name:     "mention in link format",
			text:     "See <@UAAA|@user> for details",
			expected: []string{"UAAA"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseMentions(tt.text)
			if len(result) != len(tt.expected) {
				t.Fatalf("expected %v, got %v", tt.expected, result)
			}
			for i, id := range result {
				if id != tt.expected[i] {
					t.Errorf("expected [%d]=%q, got %q", i, tt.expected[i], id)
				}
			}
		})
	}
}

func TestSlackNodeIDDeterministic(t *testing.T) {
	id1 := slackNodeID("channel", "C12345")
	id2 := slackNodeID("channel", "C12345")
	if id1 != id2 {
		t.Errorf("same inputs should produce same ID: %s != %s", id1, id2)
	}

	id3 := slackNodeID("channel", "C67890")
	if id1 == id3 {
		t.Error("different inputs should produce different IDs")
	}

	id4 := slackNodeID("user", "C12345")
	if id1 == id4 {
		t.Error("different prefixes should produce different IDs")
	}
}

func TestSlackEdgeIDDeterministic(t *testing.T) {
	e1 := slackEdgeID("src-1", "tgt-1", "posted_in")
	e2 := slackEdgeID("src-1", "tgt-1", "posted_in")
	if e1 != e2 {
		t.Errorf("same inputs should produce same edge ID: %s != %s", e1, e2)
	}

	e3 := slackEdgeID("src-1", "tgt-2", "posted_in")
	if e1 == e3 {
		t.Error("different edge inputs should produce different IDs")
	}
}
