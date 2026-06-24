package query

import (
	"fmt"
	"log"
	"sync"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// PipelineMode determines which search modes to use.
type PipelineMode string

const (
	ModeAll      PipelineMode = "all"
	ModeGraph    PipelineMode = "graph"
	ModeVector   PipelineMode = "vector"
	ModeKeyword  PipelineMode = "keyword"
	ModeCommunity PipelineMode = "community"
)

// QueryPipeline orchestrates 3-way parallel search + RRF merging.
type QueryPipeline struct {
	GraphStore  store.GraphStore
	VectorStore store.VectorStore
	Mode        PipelineMode
	GraphDepth  int // 1-hop (default) or 2-hop for graph search

	// Reranker, if set, reorders the merged results by LLM-judged relevance.
	reranker *Reranker
	// RerankEnabled toggles whether reranking is applied (only meaningful when
	// a reranker is set). Defaults to true when a reranker is assigned.
	RerankEnabled bool

	// tokenBudget, if set, trims the final search results to fit within a
	// token budget before returning from Search.
	tokenBudget *TokenBudget
}

// NewQueryPipeline creates a new pipeline with the given stores.
func NewQueryPipeline(gs store.GraphStore, vs store.VectorStore, mode PipelineMode) *QueryPipeline {
	return &QueryPipeline{
		GraphStore:  gs,
		VectorStore: vs,
		Mode:        mode,
		GraphDepth:  1,
	}
}

// SetGraphDepth sets the graph traversal depth (1 or 2).
func (p *QueryPipeline) SetGraphDepth(depth int) *QueryPipeline {
	if depth < 1 {
		depth = 1
	}
	if depth > 2 {
		depth = 2
	}
	p.GraphDepth = depth
	return p
}

// SetReranker attaches an LLM-based reranker to the pipeline. When set, the
// pipeline will rerank the RRF-merged results by relevance to the query
// before returning. RerankEnabled is set to true by default.
func (p *QueryPipeline) SetReranker(r *Reranker) *QueryPipeline {
	p.reranker = r
	p.RerankEnabled = true
	return p
}

// SetTokenBudget attaches a TokenBudget to the pipeline. When set, the
// pipeline will trim the final search results to fit within the token
// budget before returning from Search.
func (p *QueryPipeline) SetTokenBudget(b *TokenBudget) *QueryPipeline {
	p.tokenBudget = b
	return p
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
			var results []model.SearchResult
			var err error
			if p.GraphDepth >= 2 {
				results, err = GraphSearchWithDepth(p.GraphStore, query, topK, p.GraphDepth)
			} else {
				results, err = GraphSearch(p.GraphStore, query, topK)
			}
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

	// Community search
	var communityResults []model.SearchResult
	var communityErr error
	if p.Mode == ModeAll || p.Mode == ModeCommunity {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ss, ok := p.GraphStore.(store.SearchStore)
			if !ok {
				communityErr = fmt.Errorf("community search requires SearchStore")
				return
			}
			keywords := extractKeywords(query)
			results, err := CommunitySearch(ss, keywords, topK)
			mu.Lock()
			communityResults = results
			communityErr = err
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
	if len(communityResults) > 0 {
		allLists = append(allLists, communityResults)
		result.CommunityCount = len(communityResults)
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

	// LLM rerank (optional): if a reranker is attached, reorder the merged
	// results by LLM-judged relevance to the query. Falls back to RRF order
	// on any failure.
	if p.reranker != nil && p.RerankEnabled {
		reranked, err := p.reranker.Rerank(query, result.SearchResults, topK)
		if err != nil {
			log.Printf("[rerank] failed, using RRF order: %v", err)
		} else {
			result.SearchResults = reranked
		}
	}

	// Token budget (optional): if a token budget is attached, trim the final
	// search results to fit within the budget before returning.
	if p.tokenBudget != nil {
		result = p.tokenBudget.ApplyBudget(result)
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
	if communityErr != nil {
		result.CommunityErr = communityErr.Error()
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
