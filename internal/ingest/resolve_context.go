package ingest

// ResolveContext provides source-agnostic context for entity resolution.
// Every data source (Slack, Linear, Notion, RSS, Kakao, MCP) builds this
// and passes it to the resolver alongside each extracted entity name.
//
// The resolver uses References for Tier 0 (exact source URI match) and
// Source/SourceID for Tier 1+ (name index filtering, channel membership).
type ResolveContext struct {
	// Source identifies the data origin: "slack", "linear", "notion",
	// "rss", "kakao", "mcp:claude-desktop", "mcp:opencode", etc.
	Source string

	// SourceID is the source-specific container ID: Slack channel ID,
	// Linear issue ID, Notion page ID, MCP conversation ID, etc.
	// Used for channel-membership disambiguation (Tier 2.5).
	SourceID string

	// References maps display names to source URIs.
	// e.g. {"김유현": "slack://user/U081FQT6ZB5", "도현구": "slack://user/U081NNRDTJS"}
	// Built by each source adapter from structured metadata (author tags,
	// assignee names, page creators, etc.).
	// Tier 0 does an exact lookup here — 100% deterministic, 0 false positives.
	References map[string]string

	// EntityType is the LLM-extracted entity type ("person", "concept", "artifact", etc.).
	// Used to gate Tier 2/3 (Korean normalization + fuzzy matching) to person entities only.
	// Non-person entities should NOT be fuzzy-matched to person names.
	EntityType string

	// ChannelName is the source channel/group name (e.g., "02_software", "01_edie").
	// Used by Tier 1.5 (context-aware disambiguation) to resolve ambiguous names
	// based on which channel the mention appeared in.
	// e.g., "영훈" in "01_edie" → 이영훈, "영훈" in "02_software" → 천영훈.
	ChannelName string
}

// NewResolveContext creates a ResolveContext with an initialized References map.
func NewResolveContext(source, sourceID string) *ResolveContext {
	return &ResolveContext{
		Source:     source,
		SourceID:   sourceID,
		References: make(map[string]string),
	}
}

// AddReference adds a display name → source_uri mapping.
func (ctx *ResolveContext) AddReference(displayName, sourceURI string) {
	if ctx == nil || displayName == "" || sourceURI == "" {
		return
	}
	if ctx.References == nil {
		ctx.References = make(map[string]string)
	}
	ctx.References[displayName] = sourceURI
}

// EmptyResolveContext returns a ResolveContext with no references.
// Used by sources that don't have structured person metadata (e.g., MCP alembic).
func EmptyResolveContext(source, sourceID string) *ResolveContext {
	return &ResolveContext{
		Source:     source,
		SourceID:   sourceID,
		References: nil, // explicitly nil — Tier 0 will skip
	}
}
