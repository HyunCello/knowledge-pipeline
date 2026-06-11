package ingest

import (
	"encoding/json"
	"testing"
)

func TestSlackClientAuthTest(t *testing.T) {
	raw := `{
		"ok": true,
		"url": "https://test.slack.com/",
		"team": "TestWorkspace",
		"user": "testbot",
		"user_id": "U12345678",
		"team_id": "T12345678"
	}`

	var result SlackAuthTestResponse
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatalf("parse auth.test response: %v", err)
	}

	if !result.OK {
		t.Errorf("expected ok=true, got false")
	}
	if result.URL != "https://test.slack.com/" {
		t.Errorf("expected url 'https://test.slack.com/', got %q", result.URL)
	}
	if result.Team != "TestWorkspace" {
		t.Errorf("expected team 'TestWorkspace', got %q", result.Team)
	}
	if result.User != "testbot" {
		t.Errorf("expected user 'testbot', got %q", result.User)
	}
	if result.UserID != "U12345678" {
		t.Errorf("expected user_id 'U12345678', got %q", result.UserID)
	}
}

func TestSlackClientAuthTest_Error(t *testing.T) {
	raw := `{
		"ok": false,
		"error": "invalid_auth"
	}`

	var result SlackAuthTestResponse
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatalf("parse auth.test error response: %v", err)
	}

	if result.OK {
		t.Error("expected ok=false for error response")
	}
	if result.Error != "invalid_auth" {
		t.Errorf("expected error 'invalid_auth', got %q", result.Error)
	}
}

func TestSlackClientParseChannel(t *testing.T) {
	raw := `{
		"ok": true,
		"channels": [
			{
				"id": "C111",
				"name": "general",
				"is_channel": true,
				"is_private": false,
				"created": "1234567890",
				"num_members": 42
			},
			{
				"id": "C222",
				"name": "private-team",
				"is_channel": false,
				"is_private": true,
				"created": "1234567900",
				"num_members": 5
			}
		],
		"response_metadata": {"next_cursor": ""}
	}`

	var result SlackConversationsListResponse
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatalf("parse conversations.list response: %v", err)
	}

	if !result.OK {
		t.Fatal("expected ok=true")
	}
	if len(result.Channels) != 2 {
		t.Fatalf("expected 2 channels, got %d", len(result.Channels))
	}

	ch1 := result.Channels[0]
	if ch1.ID != "C111" {
		t.Errorf("expected channel ID 'C111', got %q", ch1.ID)
	}
	if ch1.Name != "general" {
		t.Errorf("expected channel name 'general', got %q", ch1.Name)
	}
	if !ch1.IsChannel {
		t.Error("expected is_channel=true")
	}
	if ch1.IsPrivate {
		t.Error("expected is_private=false")
	}
	if ch1.NumMembers != 42 {
		t.Errorf("expected num_members=42, got %d", ch1.NumMembers)
	}

	ch2 := result.Channels[1]
	if ch2.ID != "C222" {
		t.Errorf("expected channel ID 'C222', got %q", ch2.ID)
	}
	if !ch2.IsPrivate {
		t.Error("expected is_private=true for private channel")
	}
}

func TestSlackClientParseChannel_Empty(t *testing.T) {
	raw := `{
		"ok": true,
		"channels": [],
		"response_metadata": {"next_cursor": ""}
	}`

	var result SlackConversationsListResponse
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatalf("parse empty conversations.list response: %v", err)
	}

	if len(result.Channels) != 0 {
		t.Errorf("expected 0 channels, got %d", len(result.Channels))
	}
}

func TestSlackClientParseHistory(t *testing.T) {
	raw := `{
		"ok": true,
		"messages": [
			{
				"type": "message",
				"user": "U111",
				"text": "Hello world",
				"ts": "1234567890.123456",
				"thread_ts": "1234567890.123456"
			},
			{
				"type": "message",
				"subtype": "bot_message",
				"bot_id": "B222",
				"text": "Automated message",
				"ts": "1234567891.654321",
				"username": "helperbot"
			},
			{
				"type": "message",
				"user": "U333",
				"text": "Reply to thread",
				"ts": "1234567892.111111",
				"thread_ts": "1234567890.123456"
			}
		],
		"has_more": false,
		"response_metadata": {"next_cursor": ""}
	}`

	var result SlackHistoryResponse
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatalf("parse conversations.history response: %v", err)
	}

	if !result.OK {
		t.Fatal("expected ok=true")
	}
	if len(result.Messages) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(result.Messages))
	}

	msg1 := result.Messages[0]
	if msg1.User != "U111" {
		t.Errorf("expected user 'U111', got %q", msg1.User)
	}
	if msg1.Text != "Hello world" {
		t.Errorf("expected text 'Hello world', got %q", msg1.Text)
	}
	if msg1.TS != "1234567890.123456" {
		t.Errorf("expected ts '1234567890.123456', got %q", msg1.TS)
	}

	// Bot message
	msg2 := result.Messages[1]
	if msg2.SubType != "bot_message" {
		t.Errorf("expected subtype 'bot_message', got %q", msg2.SubType)
	}
	if msg2.UserName != "helperbot" {
		t.Errorf("expected username 'helperbot', got %q", msg2.UserName)
	}

	// Thread reply
	msg3 := result.Messages[2]
	if msg3.ThreadTS != "1234567890.123456" {
		t.Errorf("expected thread_ts '1234567890.123456', got %q", msg3.ThreadTS)
	}
}

func TestSlackClientParseHistory_WithCursor(t *testing.T) {
	raw := `{
		"ok": true,
		"messages": [
			{"type": "message", "user": "U111", "text": "test", "ts": "1234567890.000001"}
		],
		"has_more": true,
		"response_metadata": {"next_cursor": "dXNlcl9pZD0x"}
	}`

	var result SlackHistoryResponse
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatalf("parse history with cursor: %v", err)
	}

	if !result.HasMore {
		t.Error("expected has_more=true")
	}
	if result.ResponseMetadata.NextCursor != "dXNlcl9pZD0x" {
		t.Errorf("expected next_cursor 'dXNlcl9pZD0x', got %q", result.ResponseMetadata.NextCursor)
	}
}

func TestSlackClientParseHistory_Error(t *testing.T) {
	raw := `{
		"ok": false,
		"error": "channel_not_found"
	}`

	var result SlackHistoryResponse
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatalf("parse history error response: %v", err)
	}

	if result.OK {
		t.Error("expected ok=false for error response")
	}
	if result.Error != "channel_not_found" {
		t.Errorf("expected error 'channel_not_found', got %q", result.Error)
	}
}
