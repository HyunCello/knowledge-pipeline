package linear

import (
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/hyuncello/kg/internal/model"
)

const (
	linearSource     = "linear"
	linearConfidence = 0.90
	linearRank       = "normal"
	linearCreatedBy  = "linear_ingest"
)

// deterministicUUID generates a deterministic UUID v5 from a namespace and name.
// This ensures the same Linear entity always maps to the same KG node/edge ID.
var linearNamespace = uuid.MustParse("6ba7b810-9dad-11d1-80b4-00c04fd430c8") // URL namespace

func deterministicUUID(name string) string {
	return uuid.NewSHA1(linearNamespace, []byte(name)).String()
}

// nodeID generates a deterministic node ID for a Linear entity.
func nodeID(prefix, linearID string) string {
	return deterministicUUID(fmt.Sprintf("linear:%s:%s", prefix, linearID))
}

// edgeID generates a deterministic edge ID for a Linear relation.
func edgeID(sourceNodeID, targetNodeID, relation string) string {
	return deterministicUUID(fmt.Sprintf("edge:%s:%s:%s", sourceNodeID, relation, targetNodeID))
}

// MapIssueToNode converts a LinearIssue to a KG Node.
func MapIssueToNode(issue LinearIssue) model.Node {
	desc := issue.Title
	if issue.Description != "" {
		descText := issue.Description
		if len([]rune(descText)) > 500 {
			descText = string([]rune(descText)[:500])
		}
		desc = issue.Title + " — " + descText
	}

	prov := map[string]any{
		"linearId":  issue.ID,
		"priority":  issue.Priority,
		"state":     issue.State.Name,
		"stateType": issue.State.Type,
	}
	provJSON, _ := json.Marshal(prov)

	return model.Node{
		NodeID:      nodeID("issue", issue.ID),
		Name:        issue.Title,
		EntityType:  "issue",
		Description: desc,
		Source:      linearSource,
		Category:    issue.State.Type,
		Confidence:  linearConfidence,
		Rank:        linearRank,
		CreatedBy:   linearCreatedBy,
		SourceURI:   issue.URL,
		ValidFrom:   issue.CreatedAt,
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{},
		MergeCount:  0,
	}
}

// MapProjectToNode converts a LinearProject to a KG Node.
func MapProjectToNode(project LinearProject) model.Node {
	prov := map[string]any{
		"linearId":   project.ID,
		"state":      project.State,
		"startDate":  project.StartDate,
		"targetDate": project.TargetDate,
	}
	if project.Lead != nil {
		prov["leadId"] = project.Lead.ID
	}
	provJSON, _ := json.Marshal(prov)

	desc := project.Name
	if project.Description != "" {
		desc = project.Name + " — " + project.Description
	}

	return model.Node{
		NodeID:      nodeID("project", project.ID),
		Name:        project.Name,
		EntityType:  "project",
		Description: desc,
		Source:      linearSource,
		Category:    "",
		Confidence:  linearConfidence,
		Rank:        linearRank,
		CreatedBy:   linearCreatedBy,
		SourceURI:   project.URL,
		ValidFrom:   project.StartDate,
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{},
		MergeCount:  0,
	}
}

// MapUserToNode converts a LinearUser to a KG Node.
func MapUserToNode(user LinearUser) model.Node {
	prov := map[string]any{
		"linearId":    user.ID,
		"email":       user.Email,
		"displayName": user.DisplayName,
	}
	provJSON, _ := json.Marshal(prov)

	desc := user.DisplayName
	if desc == "" {
		desc = user.Name
	}

	return model.Node{
		NodeID:      nodeID("user", user.ID),
		Name:        desc,
		EntityType:  "person",
		Description: desc,
		Source:      linearSource,
		Category:    "",
		Confidence:  linearConfidence,
		Rank:        linearRank,
		CreatedBy:   linearCreatedBy,
		SourceURI:   fmt.Sprintf("linear://user/%s", user.ID),
		ValidFrom:   "",
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{user.Name, user.Email},
		MergeCount:  0,
	}
}

// MapLabelToNode converts a LinearLabel to a KG Node.
func MapLabelToNode(label LinearLabel) model.Node {
	prov := map[string]any{
		"linearId": label.ID,
	}
	provJSON, _ := json.Marshal(prov)

	return model.Node{
		NodeID:      nodeID("label", label.ID),
		Name:        label.Name,
		EntityType:  "label",
		Description: label.Name,
		Source:      linearSource,
		Category:    "",
		Confidence:  linearConfidence,
		Rank:        linearRank,
		CreatedBy:   linearCreatedBy,
		SourceURI:   "",
		ValidFrom:   "",
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{},
		MergeCount:  0,
	}
}

// MapTeamToNode converts a LinearTeam to a KG Node.
func MapTeamToNode(team LinearTeam) model.Node {
	prov := map[string]any{
		"linearId": team.ID,
		"key":      team.Key,
	}
	provJSON, _ := json.Marshal(prov)

	desc := team.Name
	if team.Description != "" {
		desc = team.Name + " — " + team.Description
	}

	return model.Node{
		NodeID:      nodeID("team", team.ID),
		Name:        team.Name,
		EntityType:  "team",
		Description: desc,
		Source:      linearSource,
		Category:    "",
		Confidence:  linearConfidence,
		Rank:        linearRank,
		CreatedBy:   linearCreatedBy,
		SourceURI:   "",
		ValidFrom:   "",
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{team.Key},
		MergeCount:  0,
	}
}

// MapStateToNode converts a LinearState to a KG Node.
func MapStateToNode(state LinearState) model.Node {
	prov := map[string]any{
		"linearId":  state.ID,
		"stateType": state.Type,
	}
	provJSON, _ := json.Marshal(prov)

	return model.Node{
		NodeID:      nodeID("state", state.ID),
		Name:        state.Name,
		EntityType:  "status",
		Description: state.Name,
		Source:      linearSource,
		Category:    state.Type,
		Confidence:  linearConfidence,
		Rank:        linearRank,
		CreatedBy:   linearCreatedBy,
		SourceURI:   "",
		ValidFrom:   "",
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{},
		MergeCount:  0,
	}
}

// --- Edge builders ---

// newEdge creates a base Linear edge with common fields.
func newEdge(srcID, tgtID, relation, description, sourceURI, validFrom string) model.Edge {
	return model.Edge{
		EdgeID:            edgeID(srcID, tgtID, relation),
		SourceID:          srcID,
		TargetID:          tgtID,
		Relation:          relation,
		Description:       description,
		Weight:            1.0,
		Source:            linearSource,
		Category:          "",
		Confidence:        linearConfidence,
		Rank:              linearRank,
		CreatedBy:         linearCreatedBy,
		SourceURI:         sourceURI,
		ValidFrom:         validFrom,
		ValidTo:           "",
		Provenance:        "{}",
		ConflictResolution: "",
		Competing:         "",
	}
}

// BuildIssueEdges creates all edges for a given issue.
func BuildIssueEdges(issue LinearIssue) []model.Edge {
	var edges []model.Edge
	issueNodeID := nodeID("issue", issue.ID)

	// Issue → Assignee
	if issue.Assignee != nil {
		assigneeID := nodeID("user", issue.Assignee.ID)
		edges = append(edges, newEdge(
			issueNodeID, assigneeID, "assigned_to",
			fmt.Sprintf("Issue assigned to %s", issue.Assignee.DisplayName),
			issue.URL, issue.CreatedAt,
		))
	}

	// Issue → Project
	if issue.Project != nil {
		projectID := nodeID("project", issue.Project.ID)
		edges = append(edges, newEdge(
			issueNodeID, projectID, "belongs_to",
			fmt.Sprintf("Issue belongs to project %s", issue.Project.Name),
			issue.URL, issue.CreatedAt,
		))
	}

	// Issue → Labels
	for _, label := range issue.Labels.Nodes {
		labelID := nodeID("label", label.ID)
		edges = append(edges, newEdge(
			issueNodeID, labelID, "has_label",
			fmt.Sprintf("Issue has label %s", label.Name),
			issue.URL, issue.CreatedAt,
		))
	}

	// Issue → State
	if issue.State.ID != "" {
		stateID := nodeID("state", issue.State.ID)
		edges = append(edges, newEdge(
			issueNodeID, stateID, "has_status",
			fmt.Sprintf("Issue has status %s", issue.State.Name),
			issue.URL, issue.CreatedAt,
		))
	}

	return edges
}

// BuildProjectEdges creates edges for a project.
func BuildProjectEdges(project LinearProject) []model.Edge {
	var edges []model.Edge
	projectNodeID := nodeID("project", project.ID)

	// Project → Lead
	if project.Lead != nil {
		leadID := nodeID("user", project.Lead.ID)
		leadName := project.Lead.DisplayName
		if leadName == "" {
			leadName = project.Lead.Name
		}
		edges = append(edges, newEdge(
			projectNodeID, leadID, "led_by",
			fmt.Sprintf("Project led by %s", leadName),
			project.URL, project.StartDate,
		))
	}

	return edges
}

// BuildTeamEdges creates edges for a team (team → member).
func BuildTeamEdges(team LinearTeam, users []LinearUser) []model.Edge {
	var edges []model.Edge
	teamNodeID := nodeID("team", team.ID)

	for _, user := range users {
		userID := nodeID("user", user.ID)
		edges = append(edges, newEdge(
			teamNodeID, userID, "has_member",
			fmt.Sprintf("Team has member %s", user.DisplayName),
			"", "",
		))
	}

	return edges
}
