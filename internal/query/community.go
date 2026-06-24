package query

import (
	"fmt"
	"sort"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// Community represents a detected community in the graph.
type Community struct {
	ID         int
	Level      int
	ParentID   int
	Nodes      []string
	NodeCount  int
	EdgeCount  int
	Modularity float64
}

// CommunityReport is an LLM-generated summary of a community.
type CommunityReport struct {
	CommunityID int
	Title       string
	Summary     string
	KeyEntities  []string
}

// LouvainDetector implements a simplified Louvain community detection algorithm.
// It optimizes modularity by iteratively moving nodes between communities.
type LouvainDetector struct {
	graph *Graph
}

// Graph is an adjacency-list representation of the knowledge graph.
type Graph struct {
	Nodes       map[string]bool
	AdjList     map[string]map[string]float64 // node → {neighbor: weight}
	TotalWeight float64                       // 2m (sum of all edge weights)
}

// NewGraph creates an empty graph.
func NewGraph() *Graph {
	return &Graph{
		Nodes:   make(map[string]bool),
		AdjList: make(map[string]map[string]float64),
	}
}

// AddEdge adds a weighted undirected edge.
func (g *Graph) AddEdge(a, b string, weight float64) {
	g.Nodes[a] = true
	g.Nodes[b] = true
	if g.AdjList[a] == nil {
		g.AdjList[a] = make(map[string]float64)
	}
	if g.AdjList[b] == nil {
		g.AdjList[b] = make(map[string]float64)
	}
	g.AdjList[a][b] += weight
	g.AdjList[b][a] += weight
	g.TotalWeight += 2 * weight
}

// Degree returns the weighted degree of a node.
func (g *Graph) Degree(node string) float64 {
	d := 0.0
	for _, w := range g.AdjList[node] {
		d += w
	}
	return d
}

// LoadGraphFromStore builds a Graph from the store's edges.
// Accepts any SearchStore implementation (DuckDB or Neo4j).
func LoadGraphFromStore(ss store.SearchStore) (*Graph, error) {
	g := NewGraph()
	edges, err := ss.GetAllEdgesForGraph()
	if err != nil {
		return nil, fmt.Errorf("load edges: %w", err)
	}
	for _, e := range edges {
		weight := e.Weight
		if weight == 0 {
			weight = 1.0
		}
		g.AddEdge(e.SourceID, e.TargetID, weight)
	}
	return g, nil
}

// NewLouvainDetector creates a detector for the given graph.
func NewLouvainDetector(g *Graph) *LouvainDetector {
	return &LouvainDetector{graph: g}
}

// Detect runs the Louvain algorithm and returns communities.
// maxLevels controls hierarchical coarsening (default 3).
func (d *LouvainDetector) Detect(maxLevels int) []Community {
	if maxLevels < 1 {
		maxLevels = 3
	}

	// Initialize: each node is its own community
	nodeList := make([]string, 0, len(d.graph.Nodes))
	for n := range d.graph.Nodes {
		nodeList = append(nodeList, n)
	}
	sort.Strings(nodeList) // deterministic order

	community := make(map[string]int)
	for i, n := range nodeList {
		community[n] = i
	}

	bestModularity := d.computeModularity(community)
	var allCommunities []Community

	for level := 0; level < maxLevels; level++ {
		improved := d.localMove(community)
		if !improved {
			break
		}

		mod := d.computeModularity(community)
		if mod <= bestModularity+1e-10 {
			break
		}
		bestModularity = mod

		// Collect communities at this level
		comms := d.collectCommunities(community, level)
		for i := range comms {
			comms[i].Modularity = mod
		}
		allCommunities = append(allCommunities, comms...)

		// Coarsen: merge nodes in same community
		// (For simplicity, we stop after first level — most KGs are small enough)
		break
	}

	if len(allCommunities) == 0 {
		allCommunities = d.collectCommunities(community, 0)
		for i := range allCommunities {
			allCommunities[i].Modularity = bestModularity
		}
	}

	// Filter out singletons (communities with 1 node) — they're not useful
	var filtered []Community
	for _, c := range allCommunities {
		if len(c.Nodes) >= 2 {
			filtered = append(filtered, c)
		}
	}

	// Renumber IDs
	for i := range filtered {
		filtered[i].ID = i + 1
	}

	return filtered
}

// localMove iterates over all nodes and moves them to the community
// that maximizes modularity gain. Returns true if any move was made.
func (d *LouvainDetector) localMove(community map[string]int) bool {
	moved := false
	g := d.graph

	// Build community degree map
	commDegrees := make(map[int]float64)
	for node, comm := range community {
		commDegrees[comm] += g.Degree(node)
	}

	// Iterate until no improvement
	for iteration := 0; iteration < 10; iteration++ {
		anyMove := false

		for _, node := range d.sortedNodes() {
			currentComm := community[node]
			nodeDegree := g.Degree(node)

			// Compute weight to each neighboring community
			commWeights := make(map[int]float64)
			for neighbor, weight := range g.AdjList[node] {
				commWeights[community[neighbor]] += weight
			}

			// Remove node from current community
			commDegrees[currentComm] -= nodeDegree

			// Find best community
			bestComm := currentComm
			bestGain := 0.0
			for comm, k_i := range commWeights {
				// Modularity gain = (k_i_in / m) - (comm_degree * node_degree) / (2 * m^2)
				gain := k_i - (commDegrees[comm]*nodeDegree)/(g.TotalWeight)
				if gain > bestGain {
					bestGain = gain
					bestComm = comm
				}
			}

			// Move node to best community
			if bestComm != currentComm {
				community[node] = bestComm
				commDegrees[bestComm] += nodeDegree
				anyMove = true
				moved = true
			} else {
				// Put it back
				commDegrees[currentComm] += nodeDegree
			}
		}

		if !anyMove {
			break
		}
	}

	return moved
}

// computeModularity calculates the modularity Q of the current partition.
// Q = (1/2m) * Σ [A_ij - k_i*k_j/(2m)] * δ(c_i, c_j)
func (d *LouvainDetector) computeModularity(community map[string]int) float64 {
	g := d.graph
	if g.TotalWeight == 0 {
		return 0
	}

	q := 0.0
	for node, neighbors := range g.AdjList {
		for neighbor, weight := range neighbors {
			if community[node] == community[neighbor] {
				q += weight - (g.Degree(node)*g.Degree(neighbor))/g.TotalWeight
			}
		}
	}

	return q / g.TotalWeight
}

// collectCommunities groups nodes by community ID.
func (d *LouvainDetector) collectCommunities(community map[string]int, level int) []Community {
	commNodes := make(map[int][]string)
	for node, comm := range community {
		commNodes[comm] = append(commNodes[comm], node)
	}

	var communities []Community
	for commID, nodes := range commNodes {
		sort.Strings(nodes)
		edgeCount := d.countInternalEdges(nodes)
		communities = append(communities, Community{
			ID:        commID,
			Level:     level,
			Nodes:     nodes,
			EdgeCount: edgeCount,
		})
	}

	// Sort by size descending
	sort.Slice(communities, func(i, j int) bool {
		return len(communities[i].Nodes) > len(communities[j].Nodes)
	})

	return communities
}

// countInternalEdges counts edges where both endpoints are in the given node set.
func (d *LouvainDetector) countInternalEdges(nodes []string) int {
	nodeSet := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		nodeSet[n] = true
	}
	count := 0
	for _, n := range nodes {
		for neighbor := range d.graph.AdjList[n] {
			if nodeSet[neighbor] {
				count++
			}
		}
	}
	return count / 2 // each edge counted twice
}

// sortedNodes returns node IDs in sorted order for deterministic iteration.
func (d *LouvainDetector) sortedNodes() []string {
	nodes := make([]string, 0, len(d.graph.Nodes))
	for n := range d.graph.Nodes {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)
	return nodes
}

// SaveCommunities persists detected communities via the SearchStore.
func SaveCommunities(ss store.SearchStore, communities []Community) error {
	data := make([]store.CommunityData, 0, len(communities))
	for _, c := range communities {
		data = append(data, store.CommunityData{
			ID:         c.ID,
			Level:      c.Level,
			ParentID:   c.ParentID,
			NodeCount:  len(c.Nodes),
			EdgeCount:  c.EdgeCount,
			Modularity: c.Modularity,
			Nodes:      c.Nodes,
		})
	}
	return ss.ClearAndSaveCommunities(data)
}

// GetCommunityMembers retrieves all node IDs in a community.
func GetCommunityMembers(ss store.SearchStore, communityID int) ([]string, error) {
	return ss.GetCommunityMembers(communityID)
}

// ListCommunities returns all communities with their node counts.
func ListCommunities(ss store.SearchStore) ([]Community, error) {
	data, err := ss.ListAllCommunities()
	if err != nil {
		return nil, fmt.Errorf("list communities: %w", err)
	}
	communities := make([]Community, 0, len(data))
	for _, c := range data {
		communities = append(communities, Community{
			ID:         c.ID,
			Level:      c.Level,
			ParentID:   c.ParentID,
			NodeCount:  c.NodeCount,
			EdgeCount:  c.EdgeCount,
			Modularity: c.Modularity,
		})
	}
	return communities, nil
}

// CommunitySearch searches for communities containing nodes that match the query keywords.
// Returns community IDs and their member nodes.
func CommunitySearch(ss store.SearchStore, keywords []string, topK int) ([]model.SearchResult, error) {
	if len(keywords) == 0 {
		return nil, nil
	}

	matches, err := ss.SearchCommunitiesByKeywords(keywords, topK)
	if err != nil {
		return nil, fmt.Errorf("community search: %w", err)
	}

	var results []model.SearchResult
	for _, m := range matches {
		content := fmt.Sprintf("Community #%d (%d nodes, %d edges, Q=%.4f)", m.CommunityID, m.NodeCount, m.EdgeCount, m.Modularity)
		if m.Title != "" {
			content = m.Title + " — " + content
		}
		if m.Summary != "" {
			content += "\n" + m.Summary
		}
		if len(m.Members) > 0 {
			content += "\nMembers: " + joinStrings(m.Members, ", ")
		}

		results = append(results, model.SearchResult{
			DocID:   fmt.Sprintf("community:%d", m.CommunityID),
			Content: content,
			Score:   m.Modularity,
			Source:  "community",
			Metadata: map[string]any{
				"community_id": m.CommunityID,
				"node_count":   m.NodeCount,
				"edge_count":   m.EdgeCount,
				"modularity":   m.Modularity,
				"members":      m.Members,
				"title":        m.Title,
				"summary":      m.Summary,
			},
		})
	}

	return results, nil
}
