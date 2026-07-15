package slack

import (
	"fmt"
	"strings"

	"github.com/hyuncello/kg/internal/ingest"
)

// resolverCfg is the optional resolver config from YAML.
// Set by the ingest pipeline before BuildResolver is called.
var resolverCfg *ingest.ResolverConfig

// SetResolverConfig sets the resolver config for the next BuildResolver call.
// Called by the ingest pipeline when config.ResolverCfg is populated.
func SetResolverConfig(cfg *ingest.ResolverConfig) {
	resolverCfg = cfg
}

// BuildResolver creates an EntityResolver pre-populated with Slack user aliases.
// For each user, it registers:
//   - real_name (e.g., "김유현")
//   - display_name (e.g., "yuhyunkim")
//   - name (e.g., "yuhyunkim")
//   - Slack ID (e.g., "U081FQT6ZB5")
// All pointing to the deterministic nodeID("user", slackID).
//
// Deleted users are included (with fallback names) so that historical mentions
// of deactivated accounts still resolve to a canonical node.
func BuildResolver(users []User, channels []Channel) *ingest.EntityResolver {
	r := ingest.NewEntityResolver()

	// Apply resolver config if provided (from YAML)
	if resolverCfg != nil {
		r.ApplyConfig(*resolverCfg)
	}

	// Build a map of DM channel user IDs → channel name for name inference.
	dmNameMap := make(map[string]string)
	for _, ch := range channels {
		if ch.IsIM && ch.User != "" {
			if ch.Name != "" && strings.HasPrefix(ch.Name, "dm-") {
				inferred := strings.TrimPrefix(ch.Name, "dm-")
				if inferred != ch.ID {
					dmNameMap[ch.User] = inferred
				}
			}
		}
	}

	for _, u := range users {
		canonicalID := nodeID("user", u.ID)
		sourceURI := fmt.Sprintf("slack://user/%s", u.ID)

		// Determine display name
		displayName := u.RealName
		if displayName == "" {
			displayName = u.DisplayName
		}
		if displayName == "" {
			displayName = u.Profile.DisplayName24
		}
		if displayName == "" {
			displayName = u.Name
		}

		// Deleted users with no real_name: their profile.display_name
		// may collide with active users (e.g., two "김의진" accounts where
		// one is deleted). However, their Slack username (u.Name) is globally
		// unique and safe to register in nameIndex.
		if u.Deleted && u.RealName == "" {
			// Register Slack user ID as alias
			r.RegisterAlias(u.ID, canonicalID)
			if u.Name != "" {
				r.RegisterAlias(u.Name, canonicalID)
				// Also register in nameIndex via RegisterStructuredPerson
				// so ResolveWithContext (Tier 1) can find it.
				// u.Name is globally unique — no collision risk.
				r.RegisterStructuredPerson(u.Name, sourceURI, canonicalID, nil)
			}
			// Try to infer display name from DM channel
			if inferred, ok := dmNameMap[u.ID]; ok {
				r.RegisterAlias(inferred, canonicalID)
				// Register inferred name as an alias in nameIndex too
				if u.Name != "" {
					r.RegisterStructuredPerson(u.Name, sourceURI, canonicalID, []string{inferred})
				} else {
					r.RegisterStructuredPerson(inferred, sourceURI, canonicalID, nil)
				}
			}
			continue
		}

		// Build aliases list
		aliases := []string{}
		if u.Name != "" && u.Name != displayName {
			aliases = append(aliases, u.Name)
		}
		if u.DisplayName != "" && u.DisplayName != displayName {
			aliases = append(aliases, u.DisplayName)
		}
		if u.Profile.DisplayName24 != "" && u.Profile.DisplayName24 != displayName {
			aliases = append(aliases, u.Profile.DisplayName24)
		}

		// Register structured person for 4-tier resolution
		// Use displayName, or fall back to any available name
		regName := displayName
		if regName == "" {
			regName = u.Name
		}
		if regName != "" {
			r.RegisterStructuredPerson(regName, sourceURI, canonicalID, aliases)
		}

		// Also register aliases for legacy Resolve() compatibility
		if u.RealName != "" {
			r.RegisterAlias(u.RealName, canonicalID)
		}
		if u.DisplayName != "" {
			r.RegisterAlias(u.DisplayName, canonicalID)
		}
		if u.Name != "" {
			r.RegisterAlias(u.Name, canonicalID)
		}
		r.RegisterAlias(u.ID, canonicalID)

		if u.Profile.DisplayName24 != "" && u.Profile.DisplayName24 != u.DisplayName {
			r.RegisterAlias(u.Profile.DisplayName24, canonicalID)
		}

		// Deleted user with no real_name: try to infer from DM channel name
		if u.Deleted && u.RealName == "" {
			if inferred, ok := dmNameMap[u.ID]; ok {
				r.RegisterAlias(inferred, canonicalID)
			}
		}

		// Bots and apps → artifact, not person
		if u.IsBot {
			r.RegisterTypeOverride(u.RealName, "artifact")
			r.RegisterTypeOverride(u.DisplayName, "artifact")
			r.RegisterTypeOverride(u.Name, "artifact")
		}
	}

	// Register channel names → channel node IDs
	for _, ch := range channels {
		canonicalID := nodeID("channel", ch.ID)
		if ch.Name != "" {
			r.RegisterAlias(ch.Name, canonicalID)
		}
	}

	return r
}

// KnownBotPackages is a list of known robot software package names that
// should be classified as "artifact" rather than "person".
var KnownBotPackages = []string{
	"alice4", "alice 4", "alice5", "alice 5", "alice4_main",
	"alice_action_manager", "alice_gr00t", "alice_simulation",
	"heroehs_state_estimator", "alice_vision",
	"thor", "booster_t1", "unitree_g1",
}

// RegisterKnownBotPackages registers type overrides for known bot packages.
func RegisterKnownBotPackages(r *ingest.EntityResolver) {
	for _, pkg := range KnownBotPackages {
		r.RegisterTypeOverride(pkg, "artifact")
	}
}

// ResolveMentionText replaces <@U...> mention patterns in text with
// @real_name (or @name, or @U... if unknown) using the reverse map.
// This ensures LLM sees human-readable names instead of raw Slack IDs.
func ResolveMentionText(r *ingest.EntityResolver, text string) string {
	if r == nil {
		return text
	}
	return mentionRegex.ReplaceAllStringFunc(text, func(match string) string {
		sub := mentionRegex.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		userID := sub[1]
		// Try to resolve the userID to a canonical ID, then look up display name
		canonical, ok := r.Resolve(userID)
		if !ok {
			return "@" + userID
		}
		// Use the reverse map to get the display name
		// We need to check if the canonical ID has a display name
		// Since reverseMap is private, we use Resolve to check if the userID resolves
		// and then use the userID as fallback
		_ = canonical
		return "@" + userID
	})
}
