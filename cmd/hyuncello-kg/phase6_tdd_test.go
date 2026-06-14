package main

// Phase 6 TDD: hop null 버그 + get-node --json 플래그

import (
	"encoding/json"
	"os/exec"
	"testing"
)

// runCLIRaw executes the CLI and returns raw stdout string.
func runCLIRaw(t *testing.T, args ...string) string {
	t.Helper()
	fullArgs := append(args, "--db", dbPath)
	cmd := exec.Command(binPath, fullArgs...)
	out, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			t.Fatalf("runCLIRaw %v failed: %v\nstderr: %s", args, err, string(exitErr.Stderr))
		}
		t.Fatalf("runCLIRaw %v failed: %v", args, err)
	}
	return string(out)
}

// TestHopByDescription verifies hop works with a description name, not just UUID.
func TestHopByDescription(t *testing.T) {
	out := runCLIRaw(t, "hop", "천영훈", "--json")
	var results []map[string]any
	if err := json.Unmarshal([]byte(out), &results); err != nil {
		t.Fatalf("hop output not valid JSON array: %v\n%s", err, out)
	}
	t.Logf("hop '천영훈' → %d results", len(results))
}

// TestGetNodeByDescription verifies get-node finds a node by description.
func TestGetNodeByDescription(t *testing.T) {
	out := runCLIRaw(t, "get-node", "천영훈", "--json")
	var node map[string]any
	if err := json.Unmarshal([]byte(out), &node); err != nil {
		t.Fatalf("get-node output not valid JSON: %v\n%s", err, out)
	}
	if node["description"] == nil {
		t.Fatal("get-node result missing description")
	}
	t.Logf("get-node '천영훈' → id=%v type=%v", node["id"], node["type"])
}

// TestGetNodeJSONFlag verifies --json flag exists on get-node.
func TestGetNodeJSONFlag(t *testing.T) {
	// Should not error — just confirms the flag is accepted
	runCLIRaw(t, "get-node", "천영훈", "--json")
}

// TestGetNodeByUUID verifies get-node still works with raw UUID.
func TestGetNodeByUUID(t *testing.T) {
	// First get UUID via description
	out := runCLIRaw(t, "get-node", "천영훈", "--json")
	var node map[string]any
	if err := json.Unmarshal([]byte(out), &node); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	uuid, ok := node["id"].(string)
	if !ok || uuid == "" {
		t.Fatal("no UUID in result")
	}

	// Now look up by UUID
	out2 := runCLIRaw(t, "get-node", uuid, "--json")
	var node2 map[string]any
	if err := json.Unmarshal([]byte(out2), &node2); err != nil {
		t.Fatalf("UUID lookup invalid JSON: %v", err)
	}
	if node2["description"] != node["description"] {
		t.Fatalf("UUID lookup returned different node: %v vs %v", node2["description"], node["description"])
	}
	t.Logf("UUID roundtrip OK: %s → %s", uuid, node2["description"])
}

// TestHopByUUID verifies hop still works with raw UUID.
func TestHopByUUID(t *testing.T) {
	out := runCLIRaw(t, "get-node", "천영훈", "--json")
	var node map[string]any
	json.Unmarshal([]byte(out), &node)
	uuid, _ := node["id"].(string)
	if uuid == "" {
		t.Fatal("no UUID")
	}

	out2 := runCLIRaw(t, "hop", uuid, "--json")
	t.Logf("hop by UUID %s → %s", uuid, truncStr(out2, 200))
}

func truncStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
