package extract

// ExtractResult is the output of entity extraction.
type ExtractResult struct {
	Entities []Entity `json:"entities"`
	Method   string   `json:"method"` // "mecab" | "llm" | "dual"
	Count    int      `json:"count"`
}

// Entity represents an extracted entity.
type Entity struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Source      string `json:"source"` // mecab or llm
}

// Extractor is the interface for entity extraction.
type Extractor interface {
	Extract(text string) (*ExtractResult, error)
	Name() string
}
