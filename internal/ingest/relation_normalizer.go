package ingest

import (
	"strings"
)

// NormalizeRelation normalizes a relation type string to a canonical form.
//
// Steps:
//  1. Form normalization: lowercase, trim, spaces→underscores, hyphens→underscores
//  2. Korean → English mapping (작성 → authored_by, 관련 → related_to)
//  3. Tense normalization: past tense → present (requested → requests)
//  4. Synonym mapping (is_type → is_type_of, posted_to → posted_in)
//
// Structural relations (authored_by, posted_in, mentions, replies_to) are
// returned as-is — they are created by the ingest pipeline, not the LLM.
func NormalizeRelation(s string) string {
	if s == "" {
		return s
	}

	// Step 1: Form normalization
	r := strings.ToLower(strings.TrimSpace(s))
	r = strings.ReplaceAll(r, " ", "_")
	r = strings.ReplaceAll(r, "-", "_")
	// Collapse multiple underscores
	for strings.Contains(r, "__") {
		r = strings.ReplaceAll(r, "__", "_")
	}
	r = strings.Trim(r, "_")

	// Step 2: Korean → English mapping
	if en, ok := koreanRelationMap[r]; ok {
		r = en
	}

	// Step 3: Tense normalization (past → present)
	if pres, ok := tenseMap[r]; ok {
		r = pres
	}

	// Step 4: Synonym mapping
	if canon, ok := relationSynonyms[r]; ok {
		r = canon
	}

	// Step 5: Fallback — unknown relations map to related_to
	// This prevents 10,000+ unique relation types from polluting the graph.
	// Only well-known relations survive; everything else becomes related_to.
	if !isKnownRelation(r) {
		return "related_to"
	}

	return r
}

// isKnownRelation checks if a relation type is in the canonical set.
var knownRelationsSet map[string]bool

func init() {
	knownRelationsSet = make(map[string]bool)
	for _, v := range relationSynonyms {
		knownRelationsSet[v] = true
	}
	for _, v := range tenseMap {
		knownRelationsSet[v] = true
	}
	for _, v := range koreanRelationMap {
		knownRelationsSet[v] = true
	}
	// Add structural relations
	for _, r := range []string{
		"authored_by", "posted_in", "mentions", "replies_to",
		"same_as", "related_to", "part_of", "has_component",
	} {
		knownRelationsSet[r] = true
	}
}

func isKnownRelation(r string) bool {
	return knownRelationsSet[r]
}

// tenseMap maps past-tense relation verbs to present tense.
var tenseMap = map[string]string{
	"requested":             "requests",
	"requested_purchase":    "requests_purchase",
	"requested_purchase_of": "requests_purchase_of",
	"developed":             "develops",
	"manufactured":          "manufactures",
	"tested":                "tests",
	"created":               "creates",
	"modified":              "modifies",
	"released":              "releases",
	"reported":              "reports",
	"completed":             "completes",
	"installed":             "installs",
	"integrated":            "integrates",
	"deployed":              "deploys",
	"announced":             "announces",
	"evaluated":             "evaluates",
	"implemented":           "implements",
	"documented":            "documents",
	"scheduled":             "schedules",
	"organized":             "organizes",
	"purchased":             "purchases",
	"shipped":               "ships",
	"assembled":             "assembles",
	"monitored":             "monitors",
	"eliminated":            "eliminates",
	"corrected":             "corrects",
	"excluded":              "excludes",
	"adopted":               "adopts",
	"prepared":              "prepares",
	"conducted":             "conducts",
	"performed":             "performs",
	"repaired":              "repairs",
	"reworked":              "reworks",
	"renamed":               "renames",
	"removed":               "removes",
	"added":                 "adds",
	"generated":             "generates",
	"measured":              "measures",
	"analyzed":              "analyzes",
	"compared":              "compares",
	"improved":              "improves",
	"replaced":              "replaces",
	"equipped":              "equips",
	"assigned":              "assigns",
	"updated":               "updates",
	"processed":             "processes",
	"received":              "receives",
	"provided":              "provides",
	"supplied":              "supplies",
	"produced":              "produces",
	"hosted":                "hosts",
	"applied":               "applies",
	"caused":                "causes",
	"added_after":            "adds",
}

// koreanRelationMap maps Korean relation terms to English canonical forms.
var koreanRelationMap = map[string]string{
	"작성":      "authored_by",
	"관련":      "related_to",
	"포함":      "includes",
	"사용":      "uses",
	"소속":      "belongs_to",
	"수행":      "performs",
	"요구사항":    "requires",
	"비교":      "compared_to",
	"대응":      "addresses",
	"구독":      "subscribes_to",
	"지정":      "designates",
	"내보내기":    "exports",
	"배치한":     "deploys",
	"설정가능한":   "configures",
	"사용하는":    "uses",
	"작업예정인":   "plans",
	"검토중인":    "evaluates",
	"포함하는":    "includes",
	"문제발생하는":  "has_issue",
	"추가예정인":   "plans",
	"해결하는":    "resolves",
	"원인1":     "causes",
	"원인2":     "causes",
	"원인3":     "causes",
}

// relationSynonyms maps variant forms to canonical forms.
// Applied after form normalization, Korean mapping, and tense normalization.
var relationSynonyms = map[string]string{
	// type
	"is_type":     "is_type_of",
	"is_a":        "is_type_of",
	"type_of":     "is_type_of",
	"is_type_of":  "is_type_of",
	// same
	"is_same_as":  "same_as",
	"same_as":     "same_as",
	// relation
	"relates_to":  "related_to",
	"related_to":  "related_to",
	"about":       "describes",
	// part
	"is_part_of":  "part_of",
	"part_of":     "part_of",
	"component_of": "part_of",
	"has_part":    "has_component",
	"has_component": "has_component",
	// posting
	"posted_to":   "posted_in",
	"posts_in":    "posted_in",
	"posted_in":   "posted_in",
	// authored
	"authored":    "authored_by",
	"authored_by": "authored_by",
	// belongs
	"belongs_to":  "belongs_to",
	"member_of":   "belongs_to",
	// alternative
	"alternative_to":    "alternative_to",
	"used_instead_of":   "alternative_to",
	// replace
	"replaced_with":     "replaces",
	"renamed_to":        "renames",
	// develop
	"developed_by":      "developed_by",
	// manufacture
	"manufactured_by":   "manufactured_by",
	// request purchase variants
	"requests_purchase":            "requests_purchase",
	"requests_purchase_of":         "requests_purchase_of",
	// used variants
	"used_for":   "used_for",
	"used_in":    "used_in",
	"used_by":    "used_by",
	"used_at":    "used_at",
	"used_with":  "tested_with",
	// tested variants
	"tested_on":  "tested_on",
	"tested_with": "tested_with",
	"tested_at":  "tested_at",
	"tested_in":  "tested_in",
	"tested_via": "tested_with",
	// located
	"located_in": "located_in",
	"located_at": "located_at",
	// works
	"works_on":   "works_on",
	"works_at":   "works_at",
	"works_in":   "works_in",
	// has
	"has":            "has",
	"has_feature":    "has_feature",
	"has_property":   "has_property",
	"has_spec":       "has_spec",
	"has_issue":      "has_issue",
	"has_schedule_on": "scheduled_on",
	// misc common
	"based_on":        "based_on",
	"depends_on":      "depends_on",
	"connects_to":     "connects_to",
	"connected_to":    "connects_to",
	"attached_to":     "attached_to",
	"mounted_on":      "mounted_on",
	"installed_on":    "installed_on",
	"runs_on":         "runs_on",
	"hosted_on":       "hosted_on",
	"listed_on":       "listed_on",
	"responsible_for": "responsible_for",
	"involved_in":     "participates_in",
	"involves":        "involves",
	"includes":        "includes",
	"contains":        "includes",
	"targets":         "targets",
	"supports":        "supports",
	"provides":        "provides",
	"enables":         "enables",
	"requires":        "requires",
	"uses":            "uses",
	"develops":        "develops",
	"manufactures":    "manufactures",
	"produces":        "produces",
	"sells":           "sells",
	"owns":            "owns",
	"leads":           "leads",
	"manages":         "manages",
	"controls":        "controls",
	"causes":          "causes",
	"affects":         "affects",
	"improves":        "improves",
	"reduces":         "reduces",
	"replaces":        "replaces",
	"proposes":        "proposes",
	"suggests":        "suggests",
	"recommends":      "recommends",
	"describes":       "describes",
	"explains":        "explains",
	"demonstrates":    "demonstrates",
	"features":        "features",
	"operates":        "operates",
	"measures":        "measures",
	"analyzes":        "analyzes",
	"compares":        "compares",
	"evaluates":       "evaluates",
	"implements":      "implements",
	"documents":       "documents",
	"addresses":       "addresses",
	"represents":      "represents",
	"handles":         "handles",
	"configures":      "configures",
	"adjusts":         "adjusts",
	"generates":       "generates",
	"processes":       "processes",
	"supplies":        "supplies",
	"equips":          "equips",
	"assigns":         "assigns",
	"conducts":        "conducts",
	"performs":        "performs",
	"participates_in": "participates_in",
	"announces":       "announces",
	"applies":         "applies",
	"schedules":       "schedules",
	"organizes":       "organizes",
	"renames":         "renames",
	"removes":         "removes",
	"adds":            "adds",
	"installs":        "installs",
	"deploys":         "deploys",
	"integrates":      "integrates",
	"ships":           "ships",
	"assembles":       "assembles",
	"monitors":        "monitors",
	"eliminates":      "eliminates",
	"corrects":        "corrects",
	"excludes":        "excludes",
	"adopts":          "adopts",
	"prepares":        "prepares",
	"repairs":         "repairs",
	"reworks":         "reworks",
	"purchases":       "purchases",
	"requests":        "requests",
	"reports":         "reports",
	"creates":         "creates",
	"modifies":        "modifies",
	"updates":         "updates",
	"receives":        "receives",
	"covers":          "covers",
	"runs":            "runs",
	"hosts":           "hosts",
	"shares":          "shares",
	"asks_about":      "asks_about",
	"asked_about":     "asks_about",
	"discusses":       "discusses",
	"plans":           "plans",
	"resolves":        "resolves",
	"designates":      "designates",
	"subscribes_to":   "subscribes_to",
	"exports":         "exports",
	"imports":         "imports",
}
