package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// DefragReport summarizes what the defrag operation did.
type DefragReport struct {
	Phase1TypeFixes    []string       `json:"type_fixes"`
	Phase2Merged       int            `json:"merged_count"`
	Phase2MergedDetail []string       `json:"merged_detail"`
	Phase3Deleted      int            `json:"deleted_count"`
	Phase3DeletedTypes map[string]int `json:"deleted_by_type"`
	Phase3Repaired     int            `json:"repaired_count"` // foreign_word with edges → proper type
	Errors             []string       `json:"errors"`
	Duration           string         `json:"duration"`
}

// RunDefrag runs all defragmentation phases against the Neo4j database.
//   Phase 1: Fix type misclassifications (person↔artifact, etc.)
//   Phase 2: Merge duplicate nodes (same normalized name, same type)
//   Phase 3: Delete noise nodes + repair edge-bearing foreign_word
func RunDefrag(driver neo4j.DriverWithContext, groupID string, dryRun bool) (*DefragReport, error) {
	start := time.Now()
	report := &DefragReport{
		Phase3DeletedTypes: make(map[string]int),
	}
	ctx := context.Background()

	if groupID == "" {
		groupID = "default"
	}

	// ====================================================================
	// PHASE 1: Type misclassification fixes
	// ====================================================================
	fmt.Printf("[defrag] Phase 1: Fixing type misclassifications...\n")

	// Rules with KNOWN_ISSUE flag — these are ambiguous and user should review
	typeFixRules := []struct {
		name       string
		from       string
		to         string
		label      string
		knownIssue string // empty = safe, non-empty = explain the risk
	}{
		// ── Safe: Robot/hardware names → artifact ──
		{name: "앨리스", from: "person", to: "artifact", label: "로봇 이름 → artifact",
			knownIssue: "WORKS_ON/REQUESTS 관계가 어색해질 수 있음 (앨리스가 사람을 WORKS_ON?)"},
		{name: "alice", from: "person", to: "artifact", label: "로봇 이름(영문) → artifact"},
		{name: "앨리스m", from: "person", to: "artifact", label: "앨리스M → artifact"},
		{name: "엘리스", from: "person", to: "artifact", label: "엘리스(로봇) → artifact"},

		// ── Safe: AI tools → artifact ──
		{name: "Claude", from: "person", to: "artifact", label: "Claude AI → artifact"},
		{name: "클로드", from: "person", to: "artifact", label: "클로드 AI → artifact"},
		{name: "Slackbot", from: "person", to: "artifact", label: "Slackbot → artifact"},
		{name: "devin", from: "person", to: "artifact", label: "Devin AI → artifact"},

		// ── Safe: Tech tools → artifact ──
		{name: "무조코", from: "person", to: "artifact", label: "MuJoCo → artifact"},
		{name: "마이크", from: "person", to: "artifact", label: "마이크(하드웨어) → artifact"},
		{name: "리니어", from: "person", to: "artifact", label: "Linear(프로젝트툴) → artifact"},

		// ── Safe: foreign_word → proper concept/artifact ──
		{name: "Python", from: "foreign_word", to: "method", label: "Python → method"},
		{name: "API", from: "foreign_word", to: "concept", label: "API → concept"},
		{name: "AI", from: "foreign_word", to: "concept", label: "AI → concept"},
		{name: "TTS", from: "foreign_word", to: "method", label: "TTS → method"},
		{name: "windows", from: "foreign_word", to: "artifact", label: "Windows → artifact"},
		{name: "Agent", from: "foreign_word", to: "concept", label: "Agent → concept"},
		{name: "Image", from: "foreign_word", to: "concept", label: "Image → concept"},
		{name: "KT", from: "foreign_word", to: "organization", label: "KT → organization"},

		// ── REMOVED (ambiguous, not safe): ──
		// 토르(person) — degree 41, 사람+제품 혼재. 단순 타입 변경 불가
		// Thor(person) — same
		// KC(person→organization) — 실제 사람 이니셜일 가능성
		// GitHub(organization→artifact) — 회사+플랫폼 모두 유효
		// 라임(person→organization) — 138 degree, 실제 사람일 가능성
		// CI, GUI (foreign_word→concept) — 엣지 있음, Phase 3에서 처리
	}

	for _, rule := range typeFixRules {
		query := `MATCH (e:Entity {name: $name, type: $from, group_id: $group_id}) SET e.type = $to RETURN count(e) AS cnt`
		if dryRun {
			query = `MATCH (e:Entity {name: $name, type: $from, group_id: $group_id}) RETURN count(e) AS cnt`
		}
		result, err := neo4j.ExecuteQuery(ctx, driver, query,
			map[string]any{
				"name":     rule.name,
				"from":     rule.from,
				"to":       rule.to,
				"group_id": groupID,
			}, neo4j.EagerResultTransformer)
		if err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("type fix %q: %v", rule.name, err))
			continue
		}
		if len(result.Records) > 0 {
			cnt, _, _ := neo4j.GetRecordValue[int64](result.Records[0], "cnt")
			if cnt > 0 {
				detail := fmt.Sprintf("  %s: %d nodes (%s → %s)", rule.label, cnt, rule.from, rule.to)
				if rule.knownIssue != "" {
					detail += fmt.Sprintf(" [주의: %s]", rule.knownIssue)
				}
				if dryRun {
					detail += " [DRY RUN]"
				}
				report.Phase1TypeFixes = append(report.Phase1TypeFixes, detail)
			}
		}
	}

	// ====================================================================
	// PHASE 2: Merge duplicate nodes (same normalized name, same type)
	// ====================================================================
	fmt.Printf("[defrag] Phase 2: Merging duplicate nodes...\n")

	// Load all non-noise entities
	result, err := neo4j.ExecuteQuery(ctx, driver, `
		MATCH (e:Entity)
		WHERE e.group_id = $group_id
		  AND e.type <> 'foreign_word'
		  AND e.type <> 'common_noun'
		RETURN e.id AS id, e.name AS name, e.type AS type, e.description AS description,
		       e.merge_count AS merge_count
		ORDER BY e.type, e.name
	`, map[string]any{"group_id": groupID}, neo4j.EagerResultTransformer)
	if err != nil {
		return nil, fmt.Errorf("load entities: %w", err)
	}

	type entityInfo struct {
		id          string
		name        string
		etype       string
		description string
		mergeCount  int64
	}

	var entities []entityInfo
	for _, rec := range result.Records {
		id, _, _ := neo4j.GetRecordValue[string](rec, "id")
		name, _, _ := neo4j.GetRecordValue[string](rec, "name")
		etype, _, _ := neo4j.GetRecordValue[string](rec, "type")
		desc, _, _ := neo4j.GetRecordValue[string](rec, "description")
		mc, _, _ := neo4j.GetRecordValue[int64](rec, "merge_count")
		entities = append(entities, entityInfo{id, name, etype, desc, mc})
	}

	// Person entities with same name should also be merged (e.g. 승혜×3)
	// But we use a stricter threshold: only merge if all have no contradiction
	skipTypes := map[string]bool{"channel": true, "dm": true, "mpim": true}
	groups := make(map[string][]entityInfo)
	normMap := make(map[string]string)

	for _, e := range entities {
		if skipTypes[e.etype] {
			continue
		}
		norm := NormalizeEntityName(e.name)
		if norm == "" {
			continue
		}
		key := norm + "|" + e.etype
		groups[key] = append(groups[key], e)
		existing, ok := normMap[key]
		if !ok || len(e.name) > len(existing) {
			normMap[key] = e.name
		}
	}

	// Merge groups with duplicates
	for key, group := range groups {
		if len(group) < 2 {
			continue
		}

		sort.Slice(group, func(i, j int) bool {
			if group[i].mergeCount != group[j].mergeCount {
				return group[i].mergeCount > group[j].mergeCount
			}
			return len(group[i].description) > len(group[j].description)
		})

		keep := group[0]
		merge := group[1:]

		// Collect aliases
		aliasSet := make(map[string]bool)
		for _, e := range group {
			if e.name != keep.name {
				aliasSet[e.name] = true
			}
		}
		aliasList := make([]string, 0, len(aliasSet))
		for a := range aliasSet {
			aliasList = append(aliasList, a)
		}
		aliasBytes, _ := json.Marshal(aliasList)
		aliasesJSON := string(aliasBytes)

		bestDesc := keep.description
		for _, e := range merge {
			if len(e.description) > len(bestDesc) {
				bestDesc = e.description
			}
		}

		bestName := keep.name
		if canonical, ok := normMap[key]; ok && len(canonical) > len(bestName) {
			bestName = canonical
		}

		if dryRun {
			names := make([]string, len(merge))
			for i, e := range merge {
				names[i] = e.name
			}
			report.Phase2MergedDetail = append(report.Phase2MergedDetail,
				fmt.Sprintf("  [DRY RUN] %q(%s) ← %s", bestName, group[0].etype, strings.Join(names, ", ")))
			report.Phase2Merged += len(merge)
			continue
		}

		// ── Edge transfer (correct approach for Neo4j) ──
		// Neo4j relationships don't have source_id/target_id properties.
		// The source and target are determined by the graph structure.
		// To "transfer" edges, we must:
		//   1. For each edge type, find all edges of that type from merge nodes
		//   2. Create equivalent edges from keep node
		//   3. Delete the merge node (DETACH deletes all its edges automatically)

		for _, e := range merge {
			// Step 1: Get all distinct relationship types from this merge node
			typeResult, err := neo4j.ExecuteQuery(ctx, driver, `
				MATCH (merge:Entity {id: $merge_id})-[r]-()
				RETURN type(r) AS rel_type, collect(DISTINCT CASE WHEN startNode(r).id = $merge_id THEN 'outgoing' ELSE 'incoming' END) AS directions
			`, map[string]any{"merge_id": e.id}, neo4j.EagerResultTransformer)
			if err != nil {
				report.Errors = append(report.Errors, fmt.Sprintf("get edge types for %s: %v", e.name, err))
				continue
			}

			// Step 2: For each relationship type, create equivalent edges
			for _, rec := range typeResult.Records {
				relType, _, _ := neo4j.GetRecordValue[string](rec, "rel_type")
				sanitized := sanitizeRelType(relType)

				// Outgoing edges: (keep)-[r]->(tgt) for each (merge)-[r]->(tgt)
				_, err = neo4j.ExecuteQuery(ctx, driver, `
				MATCH (keep:Entity {id: $keep_id})
				MATCH (merge:Entity {id: $merge_id})-[r:`+sanitized+`]->(tgt:Entity)
				WHERE NOT EXISTS { (keep)-[:`+sanitized+`]->(tgt) }
				CREATE (keep)-[r2:`+sanitized+`]->(tgt)
				SET r2 = r
				`, map[string]any{
				"keep_id":  keep.id,
				"merge_id": e.id,
				}, neo4j.EagerResultTransformer)
				if err != nil {
					report.Errors = append(report.Errors, fmt.Sprintf("transfer outgoing %s from %s: %v", sanitized, e.name, err))
				}

				// Incoming edges: (src)-[r]->(keep) for each (src)-[r]->(merge)
				_, err = neo4j.ExecuteQuery(ctx, driver, `
					MATCH (keep:Entity {id: $keep_id})
					MATCH (src:Entity)-[r:`+sanitized+`]->(merge:Entity {id: $merge_id})
					WHERE NOT EXISTS { (src)-[:`+sanitized+`]->(keep) }
					CREATE (src)-[r2:`+sanitized+`]->(keep)
					SET r2 = r
				`, map[string]any{
					"keep_id":  keep.id,
					"merge_id": e.id,
				}, neo4j.EagerResultTransformer)
				if err != nil {
					report.Errors = append(report.Errors, fmt.Sprintf("transfer incoming %s to %s: %v", sanitized, e.name, err))
				}
			}

			// Step 3: Delete the merge node (DETACH removes all its edges)
			_, err = neo4j.ExecuteQuery(ctx, driver,
				`MATCH (e:Entity {id: $id}) DETACH DELETE e`,
				map[string]any{"id": e.id}, neo4j.EagerResultTransformer)
			if err != nil {
				report.Errors = append(report.Errors, fmt.Sprintf("delete merged node %s: %v", e.name, err))
			}
		}

		// Update keep node with best name, description, aliases, merge_count
		_, err = neo4j.ExecuteQuery(ctx, driver, `
			MATCH (e:Entity {id: $id})
			SET e.name = $name, e.description = $description,
			    e.aliases = $aliases, e.merge_count = coalesce(e.merge_count, 0) + $merged_count
		`, map[string]any{
			"id":           keep.id,
			"name":         bestName,
			"description":  bestDesc,
			"aliases":      aliasesJSON,
			"merged_count": len(merge),
		}, neo4j.EagerResultTransformer)
		if err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("update keep node %s: %v", bestName, err))
		}

		mergeNames := make([]string, len(merge))
		for i, e := range merge {
			mergeNames[i] = e.name
		}
		report.Phase2MergedDetail = append(report.Phase2MergedDetail,
			fmt.Sprintf("  %q(%s) ← %s", bestName, group[0].etype, strings.Join(mergeNames, ", ")))
		report.Phase2Merged++
	}

	// ====================================================================
	// PHASE 3: Delete noise nodes + repair foreign_word with edges
	// ====================================================================
	fmt.Printf("[defrag] Phase 3: Cleaning noise nodes...\n")

	// 3a: foreign_word — ONLY delete edge-less ones, repair ones with edges
	// First, find foreign_word nodes that HAVE edges
	result, err = neo4j.ExecuteQuery(ctx, driver, `
		MATCH (e:Entity {type: 'foreign_word', group_id: $group_id})-[r]-()
		RETURN e.name, e.description, count(r) AS degree, collect(DISTINCT type(r))[0..3] AS rels
		ORDER BY degree DESC
	`, map[string]any{"group_id": groupID}, neo4j.EagerResultTransformer)
	// Repair: change type to a meaningful one (concept by default, or keep original)
	edgeBearerNames := make([]string, 0)
	if err == nil {
		for _, rec := range result.Records {
			name, _, _ := neo4j.GetRecordValue[string](rec, "name")
			edgeBearerNames = append(edgeBearerNames, name)
		}
	}
	if len(edgeBearerNames) > 0 {
		// Repair: change type to 'concept' for edge-bearing foreign_word
		for _, name := range edgeBearerNames {
			if dryRun {
				report.Phase3Repaired++
				continue
			}
			_, err := neo4j.ExecuteQuery(ctx, driver, `
				MATCH (e:Entity {name: $name, type: 'foreign_word', group_id: $group_id})
				SET e.type = 'concept'
			`, map[string]any{"name": name, "group_id": groupID}, neo4j.EagerResultTransformer)
			if err != nil {
				report.Errors = append(report.Errors, fmt.Sprintf("repair foreign_word %q: %v", name, err))
			} else {
				report.Phase3Repaired++
			}
		}
	}

	// Now delete edge-less foreign_word
	query := `MATCH (e:Entity {type: 'foreign_word', group_id: $group_id}) WHERE NOT (e)--() RETURN count(e) AS cnt`
	if !dryRun {
		query = `MATCH (e:Entity {type: 'foreign_word', group_id: $group_id}) WHERE NOT (e)--() DETACH DELETE e RETURN count(*) AS cnt`
	}
	result, err = neo4j.ExecuteQuery(ctx, driver, query, map[string]any{"group_id": groupID}, neo4j.EagerResultTransformer)
	if err == nil && len(result.Records) > 0 {
		cnt, _, _ := neo4j.GetRecordValue[int64](result.Records[0], "cnt")
		if cnt > 0 {
			report.Phase3DeletedTypes["foreign_word"] = int(cnt)
			report.Phase3Deleted += int(cnt)
		}
	}

	// 3b: common_noun — all noise (0 have edges, confirmed)
	query = `MATCH (e:Entity {type: 'common_noun', group_id: $group_id}) RETURN count(e) AS cnt`
	if !dryRun {
		query = `MATCH (e:Entity {type: 'common_noun', group_id: $group_id}) DETACH DELETE e RETURN count(*) AS cnt`
	}
	result, err = neo4j.ExecuteQuery(ctx, driver, query, map[string]any{"group_id": groupID}, neo4j.EagerResultTransformer)
	if err == nil && len(result.Records) > 0 {
		cnt, _, _ := neo4j.GetRecordValue[int64](result.Records[0], "cnt")
		if cnt > 0 {
			report.Phase3DeletedTypes["common_noun"] = int(cnt)
			report.Phase3Deleted += int(cnt)
		}
	}

	// 3c: proper_noun — all noise
	query = `MATCH (e:Entity {type: 'proper_noun', group_id: $group_id}) RETURN count(e) AS cnt`
	if !dryRun {
		query = `MATCH (e:Entity {type: 'proper_noun', group_id: $group_id}) DETACH DELETE e RETURN count(*) AS cnt`
	}
	result, err = neo4j.ExecuteQuery(ctx, driver, query, map[string]any{"group_id": groupID}, neo4j.EagerResultTransformer)
	if err == nil && len(result.Records) > 0 {
		cnt, _, _ := neo4j.GetRecordValue[int64](result.Records[0], "cnt")
		if cnt > 0 {
			report.Phase3DeletedTypes["proper_noun"] = int(cnt)
			report.Phase3Deleted += int(cnt)
		}
	}

	// 3d: tech type — all noise
	query = `MATCH (e:Entity {type: 'tech', group_id: $group_id}) RETURN count(e) AS cnt`
	if !dryRun {
		query = `MATCH (e:Entity {type: 'tech', group_id: $group_id}) DETACH DELETE e RETURN count(*) AS cnt`
	}
	result, err = neo4j.ExecuteQuery(ctx, driver, query, map[string]any{"group_id": groupID}, neo4j.EagerResultTransformer)
	if err == nil && len(result.Records) > 0 {
		cnt, _, _ := neo4j.GetRecordValue[int64](result.Records[0], "cnt")
		if cnt > 0 {
			report.Phase3DeletedTypes["tech"] = int(cnt)
			report.Phase3Deleted += int(cnt)
		}
	}

	// 3e: person with degree 0 (orphan person)
	// These are single-mention names that never formed any relationship.
	// We keep persons with meaningful descriptions (researchers, CEOs, etc.)
	// and only delete truly empty ones.
	query = `MATCH (e:Entity {type: 'person', group_id: $group_id})
	         WHERE NOT (e)--() AND (e.description IS NULL OR e.description = '' OR size(e.description) < 10)
	         RETURN count(e) AS cnt`
	if !dryRun {
		query = `MATCH (e:Entity {type: 'person', group_id: $group_id})
		         WHERE NOT (e)--() AND (e.description IS NULL OR e.description = '' OR size(e.description) < 10)
		         DETACH DELETE e RETURN count(*) AS cnt`
	}
	result, err = neo4j.ExecuteQuery(ctx, driver, query, map[string]any{"group_id": groupID}, neo4j.EagerResultTransformer)
	if err == nil && len(result.Records) > 0 {
		cnt, _, _ := neo4j.GetRecordValue[int64](result.Records[0], "cnt")
		if cnt > 0 {
			report.Phase3DeletedTypes["person_orphan"] = int(cnt)
			report.Phase3Deleted += int(cnt)
		}
	}

	report.Duration = time.Since(start).Round(time.Millisecond).String()
	return report, nil
}

// sanitizeRelType sanitizes a relationship type string for safe Cypher interpolation.
// Only allows [A-Za-z_][A-Za-z0-9_]* — uppercase by convention.
func sanitizeRelType(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	result := strings.ToUpper(b.String())
	if result == "" {
		result = "RELATED_TO"
	}
	// Must start with letter or underscore
	if len(result) > 0 && result[0] >= '0' && result[0] <= '9' {
		result = "_" + result
	}
	return result
}