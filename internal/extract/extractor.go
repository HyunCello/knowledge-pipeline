package extract

// ExtractResult is the output of entity extraction.
type ExtractResult struct {
	Entities   []Entity    `json:"entities"`
	Relations  []Relation  `json:"relations,omitempty"`
	Method     string      `json:"method"` // "pipeline" | "mecab" | "kiwi" | "gliner" | "llm"
	Count      int         `json:"count"`
}

// Entity represents an extracted named entity.
type Entity struct {
	Name        string  `json:"name"`
	Type        string  `json:"type"`        // person, organization, tech, concept, proper_noun, common_noun, ...
	Description string  `json:"description"`
	Source      string  `json:"source"`      // "gliner" | "kiwi" | "mecab" | "llm" | "heuristic"
	Confidence  float64 `json:"confidence"`  // 0.0 ~ 1.0 — tier-specific
	Tier        int     `json:"tier"`        // 1=gliner, 2=kiwi, 3=mecab, 4=heuristic
}

// Extractor is the interface for entity extraction.
type Extractor interface {
	Extract(text string) (*ExtractResult, error)
	Name() string
}

// Relation represents an extracted relationship between two entities.
type Relation struct {
	Subject     string  `json:"subject"`
	Predicate   string  `json:"predicate"`
	Object      string  `json:"object"`
	Description string  `json:"description"`
	Confidence  float64 `json:"confidence"`
}
