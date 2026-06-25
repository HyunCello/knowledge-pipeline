package ingest

import (
	"sort"
	"strings"
)

// ChannelActivityIndex maps channel names to the set of user source URIs
// that have been active (posted messages or were @mentioned) in that channel.
//
// This is built automatically from raw data (e.g., Slack messages) and used
// by the entity resolver for context-aware disambiguation:
// when a name like "영훈" is ambiguous (matches both 천영훈 and 이영훈),
// the resolver checks which of those candidates has been active in the
// current channel. If exactly one candidate is active, that one wins.
//
// This eliminates the need for manual channel→person mapping rules in YAML.
type ChannelActivityIndex struct {
	// channel → set of source URIs
	activity map[string]map[string]bool
}

// NewChannelActivityIndex creates an empty index.
func NewChannelActivityIndex() *ChannelActivityIndex {
	return &ChannelActivityIndex{
		activity: make(map[string]map[string]bool),
	}
}

// AddActivity records that a user (by source URI) was active in a channel.
func (idx *ChannelActivityIndex) AddActivity(channelName, sourceURI string) {
	if idx == nil || channelName == "" || sourceURI == "" {
		return
	}
	key := strings.ToLower(strings.TrimSpace(channelName))
	if idx.activity[key] == nil {
		idx.activity[key] = make(map[string]bool)
	}
	idx.activity[key][sourceURI] = true
}

// IsActiveInChannel returns true if the given source URI was active in the
// given channel.
func (idx *ChannelActivityIndex) IsActiveInChannel(channelName, sourceURI string) bool {
	if idx == nil || channelName == "" || sourceURI == "" {
		return false
	}
	key := strings.ToLower(strings.TrimSpace(channelName))
	if set, ok := idx.activity[key]; ok {
		return set[sourceURI]
	}
	return false
}

// FilterCandidatesByChannel filters a list of candidate source URIs to only
// those that have been active in the given channel.
// Returns the filtered list. If no candidates are active, returns the original
// list (no information → don't filter).
func (idx *ChannelActivityIndex) FilterCandidatesByChannel(channelName string, candidates []string) []string {
	if idx == nil || channelName == "" || len(candidates) <= 1 {
		return candidates
	}
	key := strings.ToLower(strings.TrimSpace(channelName))
	activeSet, ok := idx.activity[key]
	if !ok || len(activeSet) == 0 {
		// Channel not in index — can't filter, return original
		return candidates
	}

	var filtered []string
	for _, uri := range candidates {
		if activeSet[uri] {
			filtered = append(filtered, uri)
		}
	}

	// If no candidates are active in this channel, don't filter —
	// the person might have been mentioned without posting.
	if len(filtered) == 0 {
		return candidates
	}
	return filtered
}

// ChannelCount returns the number of channels in the index.
func (idx *ChannelActivityIndex) ChannelCount() int {
	if idx == nil {
		return 0
	}
	return len(idx.activity)
}

// UserCount returns the total number of unique user URIs across all channels.
func (idx *ChannelActivityIndex) UserCount() int {
	if idx == nil {
		return 0
	}
	all := make(map[string]bool)
	for _, set := range idx.activity {
		for uri := range set {
			all[uri] = true
		}
	}
	return len(all)
}

// Stats returns a summary string for logging.
func (idx *ChannelActivityIndex) Stats() string {
	if idx == nil {
		return "disabled"
	}
	return formatCount(idx.ChannelCount()) + " channels, " + formatCount(idx.UserCount()) + " users"
}

// SortedChannelNames returns channel names sorted alphabetically (for debugging).
func (idx *ChannelActivityIndex) SortedChannelNames() []string {
	if idx == nil {
		return nil
	}
	names := make([]string, 0, len(idx.activity))
	for ch := range idx.activity {
		names = append(names, ch)
	}
	sort.Strings(names)
	return names
}

func formatCount(n int) string {
	if n >= 1000 {
		return strings.TrimRight(strings.TrimRight(
			// rough formatting without fmt to avoid import
			itoa(n/1000)+"."+
				itoa((n%1000)/100)+"k", "0"), ".")
	}
	return itoa(n)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
