package query

import (
	"sync"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// PipelineMode determines which search modes to use.
type PipelineMode string

const (
	ModeAll     PipelineMode = "all"
	ModeGraph   PipelineMode = "graph"
	ModeVector  PipelineMode = "vector"
	ModeKeyword PipelineMode = "keyword"
)

// QueryPipeline orchestrates 3-way parallel search + RRF merging.
type QueryPipeline struct {
	GraphStore  store.GraphStore
	VectorStore store.VectorStore
	Mode        PipelineMode
}

// NewQueryPipeline creates a new pipeline with the given stores.
func NewQueryPipeline(gs store.GraphStore, vs store.VectorStore, mode PipelineMode) *QueryPipeline {
	return &QueryPipeline{
		GraphStore:  gs,
		VectorStore: vs,
		Mode:        mode,
	}
}

// Search executes the KG²RAG pipeline: 3-way parallel search → RRF merge.
func (p *QueryPipeline) Search(query string, topK int) (*model.QueryResult, error) {
	result := &model.QueryResult{
		SearchOnly: true,
	}

	var (
		graphResults   []model.SearchResult
		vectorResults  []model.SearchResult
		keywordResults []model.SearchResult
		graphErr       error
		vectorErr      error
		keywordErr     error
	)

	var wg sync.WaitGroup
	var mu sync.Mutex

	// Graph search
	if p.Mode == ModeAll || p.Mode == ModeGraph {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results, err := GraphSearch(p.GraphStore, query, topK)
			mu.Lock()
			graphResults = results
			graphErr = err
			mu.Unlock()
		}()
	}

	// Vector search
	if p.Mode == ModeAll || p.Mode == ModeVector {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results, err := VectorSearch(p.VectorStore, query, topK)
			mu.Lock()
			vectorResults = results
			vectorErr = err
			mu.Unlock()
		}()
	}

	// Keyword search
	if p.Mode == ModeAll || p.Mode == ModeKeyword {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results, err := KeywordSearch(p.GraphStore, query, topK)
			mu.Lock()
			keywordResults = results
			keywordErr = err
			mu.Unlock()
		}()
	}

	wg.Wait()

	// Collect results
	var allLists [][]model.SearchResult
	if len(graphResults) > 0 {
		allLists = append(allLists, graphResults)
		result.KGCount = len(graphResults)
	}
	if len(vectorResults) > 0 {
		allLists = append(allLists, vectorResults)
		result.VectorCount = len(vectorResults)
	}
	if len(keywordResults) > 0 {
		allLists = append(allLists, keywordResults)
		result.KeywordCount = len(keywordResults)
	}

	// RRF merge if multiple sources
	if len(allLists) > 1 {
		result.SearchResults = RRFMerge(allLists, 60)
		if len(result.SearchResults) > topK {
			result.SearchResults = result.SearchResults[:topK]
		}
	} else if len(allLists) == 1 {
		result.SearchResults = allLists[0]
		if len(result.SearchResults) > topK {
			result.SearchResults = result.SearchResults[:topK]
		}
	}

	// Collect non-fatal errors
	if graphErr != nil {
		result.GraphErr = graphErr.Error()
	}
	if vectorErr != nil {
		result.VectorErr = vectorErr.Error()
	}
	if keywordErr != nil {
		result.KeywordErr = keywordErr.Error()
	}

	return result, nil
}

// SearchGraphOnly performs graph-only search (no vector/keyword).
func (p *QueryPipeline) SearchGraphOnly(query string, topK int) ([]model.SearchResult, error) {
	return GraphSearch(p.GraphStore, query, topK)
}

// SearchKeywordOnly performs keyword-only search.
func (p *QueryPipeline) SearchKeywordOnly(query string, topK int) ([]model.SearchResult, error) {
	return KeywordSearch(p.GraphStore, query, topK)
}
