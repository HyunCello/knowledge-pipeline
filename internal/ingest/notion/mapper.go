package notion

import (
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/hyuncello/kg/internal/model"
)

const (
	notionSource     = "notion"
	notionConfidence = 0.85
	notionRank       = "normal"
	notionCreatedBy  = "notion_ingest"
)

// notionNamespace is a separate UUID v5 namespace for Notion entities
// to avoid collisions with Linear namespace.
var notionNamespace = uuid.MustParse("6ba7b811-9dad-11d1-80b4-00c04fd430c8") // URL namespace (variant)

// notionNodeID generates a deterministic node ID for a Notion entity.
func notionNodeID(prefix, notionID string) string {
	name := fmt.Sprintf("notion:%s:%s", prefix, notionID)
	return uuid.NewSHA1(notionNamespace, []byte(name)).String()
}

// notionEdgeID generates a deterministic edge ID for a Notion relation.
func notionEdgeID(srcID, tgtID, relation string) string {
	name := fmt.Sprintf("notion-edge:%s:%s:%s", srcID, relation, tgtID)
	return uuid.NewSHA1(notionNamespace, []byte(name)).String()
}

// DB category mapping
var dbCategoryMap = map[string]string{
	"3568891f-92a7-8043-85c2-d5796c1e7f62": "schedule", // 조회 DB
	"35a8891f-92a7-802b-b5ff-fe572b661370": "review",   // 종료 DB
}

// getCategoryForDB returns the category for a database ID.
func getCategoryForDB(dbID string) string {
	if cat, ok := dbCategoryMap[dbID]; ok {
		return cat
	}
	return "page"
}

// getNotionProp extracts a NotionProp by name from the page properties.
func getNotionProp(page NotionPage, name string) (NotionProp, bool) {
	p, ok := page.Properties[name]
	return p, ok
}

// getTitle extracts the title from page properties.
func getTitle(page NotionPage) string {
	for _, prop := range page.Properties {
		if prop.Type == "title" && len(prop.Title) > 0 {
			result := ""
			for _, rt := range prop.Title {
				result += rt.PlainText
			}
			return result
		}
	}
	return ""
}

// getSelect extracts a select property value.
func getSelect(page NotionPage, name string) string {
	prop, ok := getNotionProp(page, name)
	if !ok || prop.Select == nil {
		return ""
	}
	return prop.Select.Name
}

// getDate extracts a date property value.
func getDate(page NotionPage, name string) (start, end string) {
	prop, ok := getNotionProp(page, name)
	if !ok || prop.Date == nil {
		return "", ""
	}
	return prop.Date.Start, prop.Date.End
}

// getPeople extracts people property values.
func getPeople(page NotionPage, name string) []NotionPerson {
	prop, ok := getNotionProp(page, name)
	if !ok {
		return nil
	}
	return prop.People
}

// getRelations extracts relation property values.
func getRelations(page NotionPage, name string) []NotionRelationRef {
	prop, ok := getNotionProp(page, name)
	if !ok {
		return nil
	}
	return prop.Relation
}

// getURL extracts a URL property value.
func getURLProp(page NotionPage, name string) string {
	prop, ok := getNotionProp(page, name)
	if !ok {
		return ""
	}
	return prop.URL
}

// getStatus extracts a status property value.
func getStatus(page NotionPage, name string) string {
	prop, ok := getNotionProp(page, name)
	if !ok || prop.Status == nil {
		return ""
	}
	return prop.Status.Name
}

// getRichText extracts a rich_text property value.
func getRichText(page NotionPage, name string) string {
	prop, ok := getNotionProp(page, name)
	if !ok {
		return ""
	}
	result := ""
	for _, rt := range prop.RichText {
		result += rt.PlainText
	}
	return result
}

// MapPageToNode converts a NotionPage to a KG Node.
func MapPageToNode(page NotionPage) model.Node {
	title := getTitle(page)
	dbID := page.Parent.DatabaseID
	category := getCategoryForDB(dbID)

	// Determine entity type from select properties or DB category
	entityType := "page"
	if category == "schedule" {
		entityType = "schedule"
	} else if category == "review" {
		entityType = "review"
	}

	// Check for select-based type override
	selectType := getSelect(page, "유형")
	if selectType == "" {
		selectType = getSelect(page, "Type")
	}
	if selectType != "" {
		entityType = selectType
	}

	// Build description
	desc := title
	if desc == "" {
		desc = page.ID
	}

	// Build provenance
	prov := map[string]any{
		"notionId":   page.ID,
		"databaseId": dbID,
		"category":   category,
	}

	// Add select to provenance if available
	if s := getSelect(page, "상태"); s != "" {
		prov["status"] = s
	} else if s := getStatus(page, "상태"); s != "" {
		prov["status"] = s
	}
	if s := getSelect(page, "유형"); s != "" {
		prov["type"] = s
	}

	provJSON, _ := json.Marshal(prov)

	// Extract date properties for valid_from/valid_to
	validFrom := page.CreatedTime
	validTo := ""

	// Try common date property names
	dateNames := []string{"날짜", "Date", "기간", "시작일", "완료일", "Start", "End"}
	for _, dn := range dateNames {
		start, end := getDate(page, dn)
		if start != "" {
			validFrom = start
		}
		if end != "" {
			validTo = end
		}
	}

	// Build source URI
	sourceURI := page.URL

	// Build aliases from select properties
	var aliases []string
	for _, prop := range page.Properties {
		if prop.Type == "select" && prop.Select != nil && prop.Select.Name != "" {
			aliases = append(aliases, prop.Select.Name)
		}
	}

	return model.Node{
		NodeID:      notionNodeID("page", page.ID),
		Name:        getTitle(page),
		EntityType:  entityType,
		Description: desc,
		Source:      notionSource,
		Category:    category,
		Confidence:  notionConfidence,
		Rank:        notionRank,
		CreatedBy:   notionCreatedBy,
		SourceURI:   sourceURI,
		ValidFrom:   validFrom,
		ValidTo:     validTo,
		Provenance:  string(provJSON),
		Aliases:     aliases,
		MergeCount:  0,
	}
}

// MapDatabaseToNode converts a NotionDatabase to a KG Node.
func MapDatabaseToNode(db NotionDatabase) model.Node {
	// Extract database title
	title := ""
	for _, rt := range db.Title {
		title += rt.PlainText
	}

	category := getCategoryForDB(db.ID)

	prov := map[string]any{
		"notionId": db.ID,
	}
	provJSON, _ := json.Marshal(prov)

	return model.Node{
		NodeID:      notionNodeID("database", db.ID),
		Name:        title,
		EntityType:  "database",
		Description: title,
		Source:      notionSource,
		Category:    category,
		Confidence:  notionConfidence,
		Rank:        notionRank,
		CreatedBy:   notionCreatedBy,
		SourceURI:   db.URL,
		ValidFrom:   "",
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{},
		MergeCount:  0,
	}
}

// MapPropertyToEdge creates an edge from a relation property.
func MapPropertyToEdge(prop NotionProp, page NotionPage, relatedPage *NotionPage) model.Edge {
	srcNodeID := notionNodeID("page", page.ID)

	var tgtNodeID string
	var tgtDesc string
	if relatedPage != nil {
		tgtNodeID = notionNodeID("page", relatedPage.ID)
		tgtDesc = getTitle(*relatedPage)
	} else if len(prop.Relation) > 0 {
		// Use relation ID directly if no resolved page
		tgtNodeID = notionNodeID("page", prop.Relation[0].ID)
		tgtDesc = prop.Relation[0].ID
	}

	relation := "related_to"
	if prop.Type == "relation" {
		relation = "related_to"
	}

	desc := fmt.Sprintf("Notion page relation: %s", tgtDesc)
	sourceURI := page.URL

	return model.Edge{
		EdgeID:            notionEdgeID(srcNodeID, tgtNodeID, relation),
		SourceID:          srcNodeID,
		TargetID:          tgtNodeID,
		Relation:          relation,
		Description:       desc,
		Weight:            1.0,
		Source:            notionSource,
		Category:          "",
		Confidence:        notionConfidence,
		Rank:              notionRank,
		CreatedBy:         notionCreatedBy,
		SourceURI:         sourceURI,
		ValidFrom:         page.CreatedTime,
		ValidTo:           "",
		Provenance:        "{}",
		ConflictResolution: "",
		Competing:         "",
	}
}

// BuildPageEdges creates all edges for a given Notion page.
func BuildPageEdges(page NotionPage) []model.Edge {
	var edges []model.Edge
	pageNodeID := notionNodeID("page", page.ID)

	// 1. People → person nodes + edges
	for _, propName := range sortedKeys(page.Properties) {
		prop := page.Properties[propName]
		if prop.Type != "people" || len(prop.People) == 0 {
			continue
		}
		for _, person := range prop.People {
			personNodeID := notionNodeID("person", person.ID)
			edges = append(edges, model.Edge{
				EdgeID:            notionEdgeID(pageNodeID, personNodeID, "has_person"),
				SourceID:          pageNodeID,
				TargetID:          personNodeID,
				Relation:          "has_person",
				Description:       fmt.Sprintf("Notion page has person %s", person.Name),
				Weight:            1.0,
				Source:            notionSource,
				Category:          "",
				Confidence:        notionConfidence,
				Rank:              notionRank,
				CreatedBy:         notionCreatedBy,
				SourceURI:         page.URL,
				ValidFrom:         page.CreatedTime,
				ValidTo:           "",
				Provenance:        "{}",
				ConflictResolution: "",
				Competing:         "",
			})
		}
	}

	// 2. Relation → edges
	for _, propName := range sortedKeys(page.Properties) {
		prop := page.Properties[propName]
		if prop.Type != "relation" || len(prop.Relation) == 0 {
			continue
		}
		for _, rel := range prop.Relation {
			tgtNodeID := notionNodeID("page", rel.ID)
			edges = append(edges, model.Edge{
				EdgeID:            notionEdgeID(pageNodeID, tgtNodeID, "related_to"),
				SourceID:          pageNodeID,
				TargetID:          tgtNodeID,
				Relation:          "related_to",
				Description:       fmt.Sprintf("Notion page relation to %s", truncateStr(rel.ID, 8)),
				Weight:            1.0,
				Source:            notionSource,
				Category:          "",
				Confidence:        notionConfidence,
				Rank:              notionRank,
				CreatedBy:         notionCreatedBy,
				SourceURI:         page.URL,
				ValidFrom:         page.CreatedTime,
				ValidTo:           "",
				Provenance:        "{}",
				ConflictResolution: "",
				Competing:         "",
			})
		}
	}

	// 3. Parent database → belongs_to edge
	if page.Parent.DatabaseID != "" {
		dbNodeID := notionNodeID("database", page.Parent.DatabaseID)
		edges = append(edges, model.Edge{
			EdgeID:            notionEdgeID(pageNodeID, dbNodeID, "belongs_to"),
			SourceID:          pageNodeID,
			TargetID:          dbNodeID,
			Relation:          "belongs_to",
			Description:       fmt.Sprintf("Notion page belongs to database %s", truncateStr(page.Parent.DatabaseID, 8)),
			Weight:            1.0,
			Source:            notionSource,
			Category:          "",
			Confidence:        notionConfidence,
			Rank:              notionRank,
			CreatedBy:         notionCreatedBy,
			SourceURI:         page.URL,
			ValidFrom:         page.CreatedTime,
			ValidTo:           "",
			Provenance:        "{}",
			ConflictResolution: "",
			Competing:         "",
		})
	}

	return edges
}

// BuildPersonNodes creates person nodes from people properties in a page.
func BuildPersonNodes(page NotionPage) []model.Node {
	var nodes []model.Node
	seen := make(map[string]bool)

	for _, propName := range sortedKeys(page.Properties) {
		prop := page.Properties[propName]
		if prop.Type != "people" || len(prop.People) == 0 {
			continue
		}
		for _, person := range prop.People {
			if seen[person.ID] {
				continue
			}
			seen[person.ID] = true

			prov := map[string]any{
				"notionId": person.ID,
			}
			provJSON, _ := json.Marshal(prov)

			desc := person.Name
			if desc == "" {
				desc = person.ID
			}

			nodes = append(nodes, model.Node{
				NodeID:      notionNodeID("person", person.ID),
				Name:        person.Name,
				EntityType:  "person",
				Description: desc,
				Source:      notionSource,
				Category:    "",
				Confidence:  notionConfidence,
				Rank:        notionRank,
				CreatedBy:   notionCreatedBy,
				SourceURI:   "",
				ValidFrom:   "",
				ValidTo:     "",
				Provenance:  string(provJSON),
				Aliases:     []string{person.Email},
				MergeCount:  0,
			})
		}
	}

	return nodes
}

// sortedKeys returns sorted property keys for deterministic iteration.
func sortedKeys(m map[string]NotionProp) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// Simple sort for deterministic ordering
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[i] > keys[j] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	return keys
}

// truncateStr truncates a string to maxLen characters, appending "..." if truncated.
func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
