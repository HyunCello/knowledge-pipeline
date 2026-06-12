package extract

import "fmt"

// DualExtractor tries MeCab first, falls back to LLM if MeCab returns nothing.
type DualExtractor struct {
	mecab *MecabExtractor
	llm   *LLMExtractor
}

func NewDualExtractor(llmAPIBase, llmModel, llmAPIKey string) *DualExtractor {
	return &DualExtractor{
		mecab: NewMecabExtractor(""),
		llm:   NewLLMExtractor(llmAPIBase, llmModel, llmAPIKey),
	}
}

func (e *DualExtractor) Name() string { return "dual" }

func (e *DualExtractor) Extract(text string) (*ExtractResult, error) {
	// Try MeCab first
	mecabResult, err := e.mecab.Extract(text)
	if err == nil && mecabResult != nil && mecabResult.Count > 0 {
		mecabResult.Method = "dual(mecab)"
		return mecabResult, nil
	}

	// Fallback to LLM
	llmResult, err := e.llm.Extract(text)
	if err != nil {
		return nil, fmt.Errorf("dual extract: mecab empty, llm failed: %w", err)
	}
	if llmResult != nil {
		llmResult.Method = "dual(llm_fallback)"
	}
	return llmResult, nil
}
