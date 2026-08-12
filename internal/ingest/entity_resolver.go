package ingest

import (
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/hyuncello/kg/internal/model"
)

// EntityResolver normalizes entity names to canonical node IDs.
// It maintains an alias map built from structured data (e.g., Slack users)
// so that LLM-extracted names like "Kim Yu-hyun" or "U081FQT6ZB5" resolve
// to the same canonical UUID as "김유현".
//
// The resolver supports two modes:
//   - Resolve(name): legacy exact-match lookup (backward compatible)
//   - ResolveWithContext(name, ctx): 4-tier resolution pipeline with
//     source context, Korean normalization, and fuzzy matching
type EntityResolver struct {
	mu       sync.RWMutex
	aliasMap map[string]string // alias (lowercase) → canonical node ID
	// reverseMap maps canonical node ID → preferred display name.
	// Used for mention text replacement (<@U...> → @name).
	reverseMap map[string]string
	// typeOverrides reclassifies entities by name (e.g., bot packages → artifact)
	typeOverrides map[string]string

	// --- New fields for 4-tier resolution ---

	// nameIndex maps normalized names → list of source URIs.
	// Multiple URIs per name = possible homonym (동명이인).
	// e.g. {"김유현": ["slack://user/U081FQT6ZB5"], "유현": ["slack://user/U081FQT6ZB5"]}
	nameIndex map[string][]string

	// uriIndex maps source URI → canonical node ID (UUID).
	// e.g. {"slack://user/U081FQT6ZB5": "34748ee1-..."}
	uriIndex map[string]string

	// normalizer for Korean name processing (성 떼기, 호칭 stripping)
	normalizer *KoreanNameNormalizer

	// fuzzy for entropy-gated JaroWinkler matching
	fuzzy *FuzzyMatcher

	// --- Config-driven special cases ---

	// blocklist: names that should never be resolved or created as person.
	blocklist map[string]bool

	// disambiguation: ambiguous name → preferred source_uri.
	// e.g. {"영훈": "slack://user/U0827J85M0A"}  # 영훈 → 천영훈
	disambiguation map[string]string

	// contextRules: channel-conditional disambiguation rules.
	// Evaluated in order when a name is ambiguous (multiple nameIndex matches).
	// First matching rule wins. Falls through to global disambiguation if no match.
	// e.g., [{When:{Channel:"01_edie"}, Resolve:{"영훈":"slack://user/U0AD537AMKJ"}}]
	contextRules []ContextRuleConfig

	// channelActivity: automatic channel→user activity index.
	// Built from raw data (who posted or was @mentioned in each channel).
	// Used for data-driven disambiguation: if "영훈" is ambiguous and only
	// 천영훈 has been active in channel "02_software", resolve to 천영훈.
	// This is the primary disambiguation mechanism — contextRules (YAML) is fallback.
	channelActivity *ChannelActivityIndex

	// coOccurrence: tracks entity name co-occurrence within chunks.
	// Used as the sim_co signal from Hindsight eq. 2 to boost fuzzy matching
	// when two names appear in similar contexts.
	coOccurrence *CoOccurrenceIndex

	// decisionLog: records auto-made disambiguation decisions for user review.
	// Pending decisions need user confirmation. Confirmed decisions are cached
	// and applied directly. Rejected decisions cause fallback to new node.
	decisionLog *DecisionLog
}

// NewEntityResolver creates an empty resolver.
func NewEntityResolver() *EntityResolver {
	return &EntityResolver{
		aliasMap:      make(map[string]string),
		reverseMap:    make(map[string]string),
		typeOverrides: make(map[string]string),
		nameIndex:     make(map[string][]string),
		uriIndex:      make(map[string]string),
		normalizer:    NewKoreanNameNormalizer(),
		fuzzy:         NewFuzzyMatcher(),
	}
}

// ApplyConfig applies resolver configuration from YAML.
// This is called after NewEntityResolver and before RegisterStructuredPerson,
// so that manual aliases, blocklist, and type overrides are in place first.
func (r *EntityResolver) ApplyConfig(cfg ResolverConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Blocklist
	r.blocklist = make(map[string]bool)
	for _, name := range cfg.Blocklist {
		r.blocklist[strings.ToLower(strings.TrimSpace(name))] = true
	}

	// Disambiguation
	r.disambiguation = make(map[string]string)
	for name, uri := range cfg.Disambiguation {
		r.disambiguation[strings.ToLower(strings.TrimSpace(name))] = uri
	}

	// Context rules
	r.contextRules = cfg.ContextRules

	// Type overrides
	for name, entityType := range cfg.TypeOverrides {
		r.typeOverrides[strings.ToLower(strings.TrimSpace(name))] = entityType
	}

	// Extra honorifics
	if len(cfg.ExtraHonorifics) > 0 && r.normalizer != nil {
		r.normalizer.AddHonorifics(cfg.ExtraHonorifics)
	}

	// Extra surnames
	if len(cfg.ExtraSurnames) > 0 && r.normalizer != nil {
		r.normalizer.AddSurnames(cfg.ExtraSurnames)
	}

	// Fuzzy threshold
	if cfg.FuzzyThreshold > 0 && r.fuzzy != nil {
		r.fuzzy.MinSimilarity = cfg.FuzzyThreshold
	}

	// Disable fuzzy
	if cfg.DisableFuzzy {
		r.fuzzy = nil
	}

	// Manual aliases — register into nameIndex + uriIndex
	// These map a name directly to a source_uri, bypassing all tiers.
	// The source_uri must already be in uriIndex (registered via RegisterStructuredPerson),
	// OR we create a synthetic entry.
	for name, uri := range cfg.Aliases {
		nameKey := strings.ToLower(strings.TrimSpace(name))
		r.nameIndex[nameKey] = appendUnique(r.nameIndex[nameKey], uri)
		// If uri not in uriIndex yet, we'll resolve it later when the
		// structured person is registered. For now, just ensure nameIndex has it.
	}

	log.Printf("[resolver] Applied config: %d aliases, %d disambiguation, %d context_rules, %d blocklist, %d type overrides, %d extra honorifics, %d extra surnames, fuzzy=%v threshold=%.2f",
		len(cfg.Aliases), len(cfg.Disambiguation), len(cfg.ContextRules),
		len(cfg.Blocklist), len(cfg.TypeOverrides), len(cfg.ExtraHonorifics), len(cfg.ExtraSurnames),
		!cfg.DisableFuzzy, cfg.FuzzyThreshold)
}

// ResolverConfig is the resolver-specific config (subset of config.ResolverCfg).
// Defined here to avoid import cycle.
type ResolverConfig struct {
	Aliases         map[string]string
	Disambiguation  map[string]string
	Blocklist       []string
	TypeOverrides   map[string]string
	ExtraHonorifics []string
	ExtraSurnames   []string
	FuzzyThreshold  float64
	DisableFuzzy    bool
	ContextRules    []ContextRuleConfig
}

// ContextRuleConfig is the ingest-layer representation of a context rule.
type ContextRuleConfig struct {
	When    ContextConditionConfig
	Resolve map[string]string
}

// ContextConditionConfig is the ingest-layer condition.
type ContextConditionConfig struct {
	Channel string
}

// Normalizer returns the Korean name normalizer used by this resolver.
// Source adapters use it to pre-compute normalized forms for References.
func (r *EntityResolver) Normalizer() *KoreanNameNormalizer {
	return r.normalizer
}

// SetChannelActivity sets the channel activity index for data-driven
// disambiguation. This should be called after BuildResolver and before
// chunk processing.
func (r *EntityResolver) SetChannelActivity(idx *ChannelActivityIndex) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.channelActivity = idx
}

// SetCoOccurrence sets the co-occurrence index for context-aware fuzzy matching.
// When set, Tier 3 (fuzzy) uses co-occurrence overlap as a boost signal:
// if a fuzzy candidate has high associate overlap with the query name,
// the effective matching threshold is lowered (more permissive).
//
// This implements the sim_co term from Hindsight eq. 2.
func (r *EntityResolver) SetCoOccurrence(idx *CoOccurrenceIndex) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.coOccurrence = idx
}

// SetDecisionLog sets the decision log for recording auto-made disambiguation
// decisions that need user review.
func (r *EntityResolver) SetDecisionLog(dl *DecisionLog) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.decisionLog = dl
}

// RegisterAlias maps an alias string to a canonical node ID.
// Multiple aliases can point to the same canonical ID.
// All aliases are stored lowercase for case-insensitive matching.
// The first alias registered for a canonical ID becomes the display name
// in the reverse map (used for mention text replacement).
//
// If a sourceURI is associated with this alias (via a prior RegisterStructuredPerson
// call for the same canonicalID), the alias is also added to nameIndex.
func (r *EntityResolver) RegisterAlias(alias, canonicalID string) {
	if alias == "" || canonicalID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := strings.ToLower(strings.TrimSpace(alias))
	r.aliasMap[key] = canonicalID
	// Set reverse map only if not already set (first registered name wins)
	if _, exists := r.reverseMap[canonicalID]; !exists {
		r.reverseMap[canonicalID] = alias // preserve original case
	}
	// Also add to nameIndex if we know the sourceURI for this canonicalID
	for uri, cid := range r.uriIndex {
		if cid == canonicalID {
			r.nameIndex[key] = appendUnique(r.nameIndex[key], uri)
			break
		}
	}
}

// RegisterTypeOverride reclassifies an entity by name.
// e.g., RegisterTypeOverride("alice4_main", "artifact") changes a node
// that would be "person" to "artifact".
func (r *EntityResolver) RegisterTypeOverride(name, entityType string) {
	if name == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.typeOverrides[strings.ToLower(strings.TrimSpace(name))] = entityType
}

// RegisterStructuredPerson registers a structured person (from Slack/Linear/Notion)
// into the name index and URI index for 4-tier resolution.
//
// displayName: the person's name as shown in the source (e.g., "김유현")
// sourceURI: the source-specific URI (e.g., "slack://user/U081FQT6ZB5")
// canonicalID: the UUID that this person maps to
// aliases: additional names/aliases for this person (e.g., ["yuhyunkim", "유현"])
//
// This populates:
//   - nameIndex: displayName + each alias → sourceURI
//   - uriIndex: sourceURI → canonicalID
//   - aliasMap: displayName + each alias → canonicalID (for legacy Resolve)
func (r *EntityResolver) RegisterStructuredPerson(displayName, sourceURI, canonicalID string, aliases []string) {
	if displayName == "" || sourceURI == "" || canonicalID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	// Register in uriIndex
	r.uriIndex[sourceURI] = canonicalID

	// Register displayName in nameIndex
	key := strings.ToLower(strings.TrimSpace(displayName))
	r.nameIndex[key] = appendUnique(r.nameIndex[key], sourceURI)

	// Also register in aliasMap for legacy Resolve()
	r.aliasMap[key] = canonicalID
	if _, exists := r.reverseMap[canonicalID]; !exists {
		r.reverseMap[canonicalID] = displayName
	}

	// Register each alias
	for _, alias := range aliases {
		if alias == "" {
			continue
		}
		aliasKey := strings.ToLower(strings.TrimSpace(alias))
		r.nameIndex[aliasKey] = appendUnique(r.nameIndex[aliasKey], sourceURI)
		r.aliasMap[aliasKey] = canonicalID
	}

	// Also register normalized forms (성 떼기, 호칭 stripping) into nameIndex
	if r.normalizer != nil {
		normalized, changed := r.normalizer.Normalize(displayName)
		if changed {
			normKey := strings.ToLower(strings.TrimSpace(normalized))
			r.nameIndex[normKey] = appendUnique(r.nameIndex[normKey], sourceURI)
		}
		// Also normalize each alias
		for _, alias := range aliases {
			if alias == "" {
				continue
			}
			aliasNorm, aliasChanged := r.normalizer.Normalize(alias)
			if aliasChanged {
				aliasNormKey := strings.ToLower(strings.TrimSpace(aliasNorm))
				r.nameIndex[aliasNormKey] = appendUnique(r.nameIndex[aliasNormKey], sourceURI)
			}
		}
	}
}

// LoadStructuredPersons bulk-registers structured persons from nodes.
// Each node should have Name, SourceURI, and NodeID set.
// This is called once at ingest start, before chunk processing.
func (r *EntityResolver) LoadStructuredPersons(nodes []model.Node) {
	count := 0
	for _, n := range nodes {
		if n.EntityType != "person" || n.SourceURI == "" || n.NodeID == "" {
			continue
		}
		displayName := n.Name
		if displayName == "" {
			displayName = n.Description
		}
		if displayName == "" {
			continue
		}
		aliases := n.Aliases
		if aliases == nil {
			aliases = []string{}
		}
		r.RegisterStructuredPerson(displayName, n.SourceURI, n.NodeID, aliases)
		count++
	}
	log.Printf("[resolver] Loaded %d structured persons into name index", count)
}

// Resolve attempts to find a canonical node ID for a given name.
// Returns the canonical ID and true if found, or the original name and false.
// This is the legacy exact-match lookup (backward compatible).
func (r *EntityResolver) Resolve(name string) (string, bool) {
	if name == "" {
		return name, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	key := strings.ToLower(strings.TrimSpace(name))
	if canonical, ok := r.aliasMap[key]; ok {
		return canonical, true
	}
	return name, false
}

// ResolveWithContext resolves an entity name using the 4-tier pipeline.
// This is the primary resolution method for LLM-extracted entities.
//
// Tier 0: Source URI exact match (ctx.References) → level4
// Tier 1: Name index exact match (nameIndex) → level4
// Tier 2: Korean normalized match (성 떼기 + 호칭 stripping) → level1
//         — ONLY for person entities (non-person names skip this tier)
// Tier 3: Fuzzy match (JaroWinkler on jamo, entropy-gated) → level1
//         — ONLY for person entities
//
// Returns (canonicalID, found, assuranceLevel).
// assuranceLevel: 4 (Tier 0/1), 1 (Tier 2/3), 0 (not found → new node)
func (r *EntityResolver) ResolveWithContext(name string, ctx *ResolveContext) (canonicalID string, found bool, assurance int) {
	if name == "" {
		return name, false, 0
	}

	// Blocklist check — drop immediately
	r.mu.RLock()
	if r.blocklist != nil && r.blocklist[strings.ToLower(strings.TrimSpace(name))] {
		r.mu.RUnlock()
		return name, false, 0
	}
	r.mu.RUnlock()

	// Determine if this is a person entity — only persons get Tier 2/3
	// (Korean normalization + fuzzy matching). Non-person entities (concepts,
	// artifacts, organizations, etc.) should NOT be fuzzy-matched to person names.
	isPerson := ctx != nil && ctx.EntityType == "person"

	// Tier 0: Source URI exact match via References
	if ctx != nil && len(ctx.References) > 0 {
		// Try exact name match
		if uri, ok := ctx.References[name]; ok {
			r.mu.RLock()
			if canonical, ok := r.uriIndex[uri]; ok {
				r.mu.RUnlock()
				return canonical, true, 4
			}
			r.mu.RUnlock()
		}
		// Try case-insensitive match
		lowerName := strings.ToLower(strings.TrimSpace(name))
		for refName, uri := range ctx.References {
			if strings.ToLower(strings.TrimSpace(refName)) == lowerName {
				r.mu.RLock()
				if canonical, ok := r.uriIndex[uri]; ok {
					r.mu.RUnlock()
					return canonical, true, 4
				}
				r.mu.RUnlock()
			}
		}
		// Try normalized match against References
		if r.normalizer != nil {
			normalized, _ := r.normalizer.Normalize(name)
			if normalized != name {
				if uri, ok := ctx.References[normalized]; ok {
					r.mu.RLock()
					if canonical, ok := r.uriIndex[uri]; ok {
						r.mu.RUnlock()
						return canonical, true, 4
					}
					r.mu.RUnlock()
				}
			}
		}
	}

	// Tier 1: Name index exact match
	r.mu.RLock()
	key := strings.ToLower(strings.TrimSpace(name))
	if uris, ok := r.nameIndex[key]; ok {
		if len(uris) == 1 {
			// Single match — deterministic
			if canonical, ok := r.uriIndex[uris[0]]; ok {
				r.mu.RUnlock()
				return canonical, true, 4
			}
		}
		// Multiple matches — try disambiguation
		if len(uris) > 1 {
			channelName := ""
			if ctx != nil {
				channelName = ctx.ChannelName
			}

			// Check decision log first: rejected decisions skip, confirmed use cache
			if r.decisionLog != nil && channelName != "" {
				if r.decisionLog.IsRejected(name, channelName) {
					// User rejected this auto-decision — skip, fall through to safe default
					r.mu.RUnlock()
					return name, false, 0
				}
				if confirmedURI, ok := r.decisionLog.GetConfirmed(name, channelName); ok {
					if canonical, ok := r.uriIndex[confirmedURI]; ok {
						r.mu.RUnlock()
						return canonical, true, 4
					}
				}
			}

			// Tier 1.5a: Data-driven disambiguation via channel activity.
			// If we know which users have been active in this channel,
			// filter candidates to only those active here.
			if ctx != nil && ctx.ChannelName != "" && r.channelActivity != nil {
				filtered := r.channelActivity.FilterCandidatesByChannel(ctx.ChannelName, uris)
				if len(filtered) == 1 {
					if canonical, ok := r.uriIndex[filtered[0]]; ok {
						// Record as pending decision for user review
						if r.decisionLog != nil && channelName != "" {
							r.decisionLog.RecordDecision(name, channelName, uris, filtered[0], "channel_activity")
						}
						r.mu.RUnlock()
						return canonical, true, 4
					}
				}
				// If still >1 after filtering, continue to next strategy
				uris = filtered
			}

			// Tier 1.5b: Manual context rules (YAML, fallback)
			if ctx != nil && ctx.ChannelName != "" && len(r.contextRules) > 0 {
				for _, rule := range r.contextRules {
					if rule.When.Channel != "" && strings.Contains(
						strings.ToLower(ctx.ChannelName),
						strings.ToLower(rule.When.Channel),
					) {
						if preferredURI, ok := rule.Resolve[name]; ok {
							if canonical, ok := r.uriIndex[preferredURI]; ok {
								// Manual rule — user explicitly set this, no review needed
								r.mu.RUnlock()
								return canonical, true, 4
							}
						}
						if preferredURI, ok := rule.Resolve[key]; ok {
							if canonical, ok := r.uriIndex[preferredURI]; ok {
								r.mu.RUnlock()
								return canonical, true, 4
							}
						}
					}
				}
			}

			// Tier 1.5c: Global disambiguation map
			// User explicitly set this in YAML — no review needed
			if r.disambiguation != nil {
				if preferredURI, ok := r.disambiguation[key]; ok {
					if canonical, ok := r.uriIndex[preferredURI]; ok {
						r.mu.RUnlock()
						return canonical, true, 4
					}
				}
			}
			// Try source filtering
			if ctx != nil && ctx.Source != "" {
				sourcePrefix := extractSourcePrefix(ctx.Source)
				filtered := filterBySource(uris, sourcePrefix)
				if len(filtered) == 1 {
					if canonical, ok := r.uriIndex[filtered[0]]; ok {
						// Source filtering is deterministic — no review needed
						r.mu.RUnlock()
						return canonical, true, 4
					}
				}
				// Still ambiguous → don't merge, fall through to Tier 2/3
			}
		}
		// Ambiguous — don't auto-merge, but continue to lower tiers
	}
	r.mu.RUnlock()

	// Tier 2: Korean normalized match (성 떼기 + 호칭 stripping)
	// ONLY for person entities — non-person names should not be normalized
	// to match person names (e.g., "점심" should not match "임재심").
	if isPerson && r.normalizer != nil {
		normalized, changed := r.normalizer.Normalize(name)
		if changed {
			r.mu.RLock()
			normKey := strings.ToLower(strings.TrimSpace(normalized))
			if uris, ok := r.nameIndex[normKey]; ok {
				if len(uris) == 1 {
					if canonical, ok := r.uriIndex[uris[0]]; ok {
						r.mu.RUnlock()
						return canonical, true, 1
					}
				}
				// Multiple — try source filter
				if len(uris) > 1 && ctx != nil && ctx.Source != "" {
					sourcePrefix := extractSourcePrefix(ctx.Source)
					filtered := filterBySource(uris, sourcePrefix)
					if len(filtered) == 1 {
						if canonical, ok := r.uriIndex[filtered[0]]; ok {
							r.mu.RUnlock()
							return canonical, true, 1
						}
					}
				}
			}
			r.mu.RUnlock()
		}
	}

	// Tier 3: Fuzzy match (JaroWinkler on jamo, entropy-gated)
	// ONLY for person entities — prevents false positives like "점심"→person
	//
	// Co-occurrence boost (Hindsight eq. 2, sim_co): if the query name and
	// a fuzzy candidate have high associate overlap (appear in similar contexts),
	// the effective matching threshold is lowered. This allows matching names
	// that are slightly different in surface form but appear in the same contexts.
	if isPerson && r.fuzzy != nil && r.normalizer != nil {
		// Normalize the query name for fuzzy matching
		queryNorm, _ := r.normalizer.Normalize(name)
		queryLower := strings.ToLower(strings.TrimSpace(queryNorm))

		// Collect all candidate names from nameIndex
		r.mu.RLock()
		var candidates []string
		for idxKey := range r.nameIndex {
			candidates = append(candidates, idxKey)
		}
		coOcc := r.coOccurrence
		r.mu.RUnlock()

		if len(candidates) > 0 {
			bestMatch, score := r.fuzzy.BestMatch(queryLower, candidates)
			if bestMatch != "" {
				// Co-occurrence boost: if the query name and best match
				// have high associate overlap, lower the threshold.
				effectiveThreshold := r.fuzzy.MinSimilarity
				if coOcc != nil && coOcc.HasAssociates(queryLower) {
					overlap := coOcc.AssociateOverlap(queryLower, bestMatch)
					if overlap > 0.3 {
						// Lower threshold proportionally to overlap
						// overlap=1.0 → threshold - 0.1
						// overlap=0.3 → threshold - 0.03
						boost := overlap * 0.1
						effectiveThreshold = r.fuzzy.MinSimilarity - boost
						log.Printf("[resolver] co-occ boost: %q↔%q overlap=%.2f, threshold %.2f→%.2f",
							queryLower, bestMatch, overlap, r.fuzzy.MinSimilarity, effectiveThreshold)
					}
				}

				if score >= effectiveThreshold {
					r.mu.RLock()
					if uris, ok := r.nameIndex[bestMatch]; ok {
						if len(uris) == 1 {
							if canonical, ok := r.uriIndex[uris[0]]; ok {
								r.mu.RUnlock()
								return canonical, true, 1
							}
						}
					}
					r.mu.RUnlock()
				}
			}
		}
	}

	// Not found — return original name, caller should create new node
	return name, false, 0
}

// ResolveType returns the overridden entity type for a name, if any.
// Returns the original type and false if no override exists.
func (r *EntityResolver) ResolveType(name, originalType string) (string, bool) {
	if name == "" {
		return originalType, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	key := strings.ToLower(strings.TrimSpace(name))
	if override, ok := r.typeOverrides[key]; ok {
		return override, true
	}
	return originalType, false
}

// ResolveNode applies alias resolution and type override to a node.
// Returns the potentially modified node and whether any change was made.
func (r *EntityResolver) ResolveNode(n *model.Node) (*model.Node, bool) {
	changed := false
	resolved := *n // copy

	// Resolve node ID via alias
	if canonical, ok := r.Resolve(n.NodeID); ok && canonical != n.NodeID {
		resolved.NodeID = canonical
		changed = true
	}

	// Apply type override
	if newType, ok := r.ResolveType(n.NodeID, n.EntityType); ok && newType != n.EntityType {
		resolved.EntityType = newType
		changed = true
	}

	return &resolved, changed
}

// ResolveNodeWithContext applies 4-tier resolution to a node using context.
// Returns the potentially modified node, whether any change was made, and the assurance level.
func (r *EntityResolver) ResolveNodeWithContext(n *model.Node, ctx *ResolveContext) (*model.Node, bool, int) {
	changed := false
	resolved := *n // copy

	// Resolve node ID via 4-tier pipeline
	assurance := 0
	if canonical, ok, a := r.ResolveWithContext(n.NodeID, ctx); ok && canonical != n.NodeID {
		resolved.NodeID = canonical
		changed = true
		assurance = a

		// If resolved to a structured person, inherit source_uri
		r.mu.RLock()
		for uri, cid := range r.uriIndex {
			if cid == canonical {
				resolved.SourceURI = uri
				break
			}
		}
		r.mu.RUnlock()
	}

	// Apply type override
	if newType, ok := r.ResolveType(n.NodeID, n.EntityType); ok && newType != n.EntityType {
		resolved.EntityType = newType
		changed = true
	}

	return &resolved, changed, assurance
}

// ResolveEdge applies alias resolution to edge source/target IDs.
// Returns the potentially modified edge and whether any change was made.
func (r *EntityResolver) ResolveEdge(e *model.Edge) (*model.Edge, bool) {
	changed := false
	resolved := *e // copy

	if canonical, ok := r.Resolve(e.SourceID); ok && canonical != e.SourceID {
		resolved.SourceID = canonical
		changed = true
	}
	if canonical, ok := r.Resolve(e.TargetID); ok && canonical != e.TargetID {
		resolved.TargetID = canonical
		changed = true
	}

	// Recompute edge ID if source or target changed
	if changed {
		resolved.EdgeID = fmt.Sprintf("%s|%s|%s", resolved.SourceID, resolved.Relation, resolved.TargetID)
	}

	return &resolved, changed
}

// ResolveEdgeWithContext applies 4-tier resolution to edge source/target IDs.
func (r *EntityResolver) ResolveEdgeWithContext(e *model.Edge, ctx *ResolveContext) (*model.Edge, bool) {
	changed := false
	resolved := *e // copy

	if canonical, ok, _ := r.ResolveWithContext(e.SourceID, ctx); ok && canonical != e.SourceID {
		resolved.SourceID = canonical
		changed = true
	}
	if canonical, ok, _ := r.ResolveWithContext(e.TargetID, ctx); ok && canonical != e.TargetID {
		resolved.TargetID = canonical
		changed = true
	}

	if changed {
		resolved.EdgeID = fmt.Sprintf("%s|%s|%s", resolved.SourceID, resolved.Relation, resolved.TargetID)
	}

	return &resolved, changed
}

// ResolveNodes applies alias resolution to a slice of nodes.
// Returns the resolved slice (same order, potentially modified IDs/types).
func (r *EntityResolver) ResolveNodes(nodes []model.Node) []model.Node {
	if r == nil || len(r.aliasMap) == 0 {
		return nodes
	}
	result := make([]model.Node, len(nodes))
	for i, n := range nodes {
		resolved, _ := r.ResolveNode(&n)
		result[i] = *resolved
	}
	return result
}

// AliasCount returns the number of registered aliases (for logging/diagnostics).
func (r *EntityResolver) AliasCount() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.aliasMap)
}

// TypeOverrideCount returns the number of registered type overrides (for logging/diagnostics).
func (r *EntityResolver) TypeOverrideCount() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.typeOverrides)
}

// NameIndexCount returns the number of unique names in the name index.
func (r *EntityResolver) NameIndexCount() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.nameIndex)
}

// URICount returns the number of source URIs in the URI index.
func (r *EntityResolver) URICount() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.uriIndex)
}

// ResolveEdges applies alias resolution to a slice of edges.
// Returns the resolved slice.
func (r *EntityResolver) ResolveEdges(edges []model.Edge) []model.Edge {
	if r == nil || len(r.aliasMap) == 0 {
		return edges
	}
	result := make([]model.Edge, len(edges))
	for i, e := range edges {
		resolved, _ := r.ResolveEdge(&e)
		result[i] = *resolved
	}
	return result
}

// lookupURIByCanonical finds the source URI for a given canonical ID.
// Returns empty string if not found.
func (r *EntityResolver) lookupURIByCanonical(canonicalID string) string {
	if r == nil || canonicalID == "" {
		return ""
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for uri, cid := range r.uriIndex {
		if cid == canonicalID {
			return uri
		}
	}
	return ""
}

// --- Helpers ---

// appendUnique appends s to list only if not already present.
func appendUnique(list []string, s string) []string {
	for _, existing := range list {
		if existing == s {
			return list
		}
	}
	return append(list, s)
}

// extractSourcePrefix extracts the source prefix for filtering.
// "slack" → "slack://", "mcp:claude-desktop" → "mcp://"
func extractSourcePrefix(source string) string {
	if strings.HasPrefix(source, "mcp:") {
		// MCP sources: "mcp:claude-desktop" → "mcp://claude-desktop"
		agent := strings.TrimPrefix(source, "mcp:")
		return "mcp://" + agent
	}
	return source + "://"
}

// filterBySource returns only URIs that start with the given source prefix.
func filterBySource(uris []string, sourcePrefix string) []string {
	var filtered []string
	for _, uri := range uris {
		if strings.HasPrefix(uri, sourcePrefix) {
			filtered = append(filtered, uri)
		}
	}
	return filtered
}
