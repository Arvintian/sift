package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Arvintian/sift/internal/llm"
	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/store"
	"github.com/Arvintian/sift/internal/vector"
)

// SearchService performs retrieval over dataset indexes.
type SearchService struct{ deps Deps }

// SearchRequest is a retrieval request (mirrors SDK RetrieveRequest).
type SearchRequest struct {
	Query               string
	DatasetID           string
	TopK                int
	RetrievalMode       string // full | smart
	SimilarityThreshold float64
	Metadata            map[string]any
	Tags                []string
	ChatHistory         []model.ChatMessage
	MaxChunksPerDoc     int
}

// Retrieve embeds the query and searches the dataset index.
func (s *SearchService) Retrieve(ctx context.Context, req *SearchRequest) (*model.SearchResponse, error) {
	start := time.Now()
	if strings.TrimSpace(req.Query) == "" {
		return nil, model.BadRequest("query is required")
	}
	ds, err := s.deps.Store.GetDataset(ctx, req.DatasetID)
	if err != nil {
		return nil, mapStoreErr(err, "dataset")
	}
	topK := req.TopK
	if topK <= 0 {
		topK = 10
	}

	embedder, err := resolveEmbedder(ctx, s.deps, ds)
	if err != nil {
		return nil, err
	}
	vecs, err := embedder.Embed(ctx, []string{req.Query})
	if err != nil {
		return nil, model.Internal(err)
	}

	// Over-fetch so post-filtering (tags/metadata/threshold) still yields
	// enough results. "smart" mode over-fetches more aggressively.
	multiplier := s.deps.SearchMultiplier
	if multiplier <= 0 {
		multiplier = 4
	}
	if req.RetrievalMode == "smart" {
		multiplier *= 2
	}
	fetchK := topK * multiplier
	if s.deps.MaxTopK > 0 && fetchK > s.deps.MaxTopK {
		fetchK = s.deps.MaxTopK
	}
	// Tags/metadata/threshold are filtered inside the vector backend
	// (see vector.SearchOptions), so the over-fetch above mostly
	// compensates for per-document deduplication.
	metaFilter := make(map[string]string, len(req.Metadata))
	for k, v := range req.Metadata {
		metaFilter[k] = fmt.Sprint(v)
	}
	hits, err := s.deps.Vectors.Search(ctx, ds.ID, vecs[0], fetchK, vector.SearchOptions{
		Tags:           req.Tags,
		Metadata:       metaFilter,
		ScoreThreshold: req.SimilarityThreshold,
	})
	if err != nil {
		return nil, model.Internal(err)
	}
	resp := &model.SearchResponse{Query: req.Query, Results: []model.SearchResult{}}
	if len(hits) == 0 {
		resp.LatencyMs = time.Since(start).Milliseconds()
		return resp, nil
	}

	chunkIDs := make([]string, len(hits))
	scoreByID := make(map[string]float64, len(hits))
	for i, h := range hits {
		chunkIDs[i] = h.ChunkID
		scoreByID[h.ChunkID] = h.Score
	}
	chunks, err := s.deps.Store.ListChunks(ctx, chunkIDs)
	if err != nil {
		return nil, model.Internal(err)
	}

	// Batch-load all referenced documents in a single query instead of
	// issuing one GetDocument per candidate chunk.
	docIDs := make([]string, 0, len(chunks))
	seen := make(map[string]bool, len(chunks))
	for _, c := range chunks {
		if !seen[c.DocumentID] {
			seen[c.DocumentID] = true
			docIDs = append(docIDs, c.DocumentID)
		}
	}
	page, err := s.deps.Store.ListDocuments(ctx, store.DocumentFilter{DatasetID: ds.ID, DocumentIDs: docIDs})
	if err != nil {
		return nil, model.Internal(err)
	}
	docsByID := make(map[string]*model.Document, len(page.Documents))
	for i := range page.Documents {
		docsByID[page.Documents[i].ID] = &page.Documents[i]
	}

	results := make([]model.SearchResult, 0, topK)
	perDoc := map[string]int{}
	for _, c := range chunks {
		if len(results) >= topK {
			break
		}
		score := scoreByID[c.ID]
		doc, ok := docsByID[c.DocumentID]
		if !ok {
			continue // orphaned chunk; skip
		}
		// Safety net for vectors upserted before tag/metadata/threshold
		// filtering moved into the vector backend.
		if req.SimilarityThreshold > 0 && score < req.SimilarityThreshold {
			continue
		}
		if !matchTags(doc.Tags, req.Tags) {
			continue
		}
		if !matchMetadata(doc.Metadata, req.Metadata) {
			continue
		}
		if req.MaxChunksPerDoc > 0 {
			if perDoc[c.DocumentID] >= req.MaxChunksPerDoc {
				continue
			}
			perDoc[c.DocumentID]++
		}
		results = append(results, model.SearchResult{
			ChunkID:       c.ID,
			DocumentID:    c.DocumentID,
			DocumentTitle: doc.Title,
			SectionTitle:  c.SectionTitle,
			Content:       c.Content,
			Score:         score,
			Metadata:      doc.Metadata,
			Tags:          doc.Tags,
		})
	}

	resp.Results = results
	resp.Total = len(results)
	resp.LatencyMs = time.Since(start).Milliseconds()
	return resp, nil
}

func matchTags(docTags, want []string) bool {
	if len(want) == 0 {
		return true
	}
	set := map[string]bool{}
	for _, t := range docTags {
		set[t] = true
	}
	for _, t := range want {
		if set[t] {
			return true
		}
	}
	return false
}

func matchMetadata(docMeta, want map[string]any) bool {
	for k, v := range want {
		cv, ok := docMeta[k]
		if !ok || fmt.Sprint(cv) != fmt.Sprint(v) {
			return false
		}
	}
	return true
}

// resolveEmbedder picks the dataset dense model, then the default embedding
// model. It fails when neither is configured.
func resolveEmbedder(ctx context.Context, deps Deps, ds *model.Dataset) (llm.Embedder, error) {
	if ds.DenseModelID != "" {
		if e, err := deps.LLM.Embedder(ds.DenseModelID); err == nil {
			return e, nil
		} else {
			deps.Logger.Warn("dense model unavailable, falling back",
				"model_id", ds.DenseModelID, "err", err)
		}
	}
	if def, err := deps.Store.FindDefaultModel(ctx, model.ModelTypeEmbedding); err == nil {
		if e, err := deps.LLM.Embedder(def.ID); err == nil {
			return e, nil
		}
	}
	return nil, model.BadRequest("no embedding model configured for this dataset")
}

// resolveChatModel picks the dataset analysis model, then the default chat
// model.
func resolveChatModel(ctx context.Context, deps Deps, ds *model.Dataset) (llm.ChatModel, error) {
	if ds.AnalysisModelID != nil && *ds.AnalysisModelID != "" {
		if c, err := deps.LLM.ChatModel(*ds.AnalysisModelID); err == nil {
			return c, nil
		} else {
			deps.Logger.Warn("analysis model unavailable, falling back",
				"model_id", *ds.AnalysisModelID, "err", err)
		}
	}
	if def, err := deps.Store.FindDefaultModel(ctx, model.ModelTypeChat); err == nil {
		if c, err := deps.LLM.ChatModel(def.ID); err == nil {
			return c, nil
		}
	}
	return nil, model.BadRequest("no chat model configured for this dataset")
}

// resolveChatModelForDataset resolves a chat model by dataset ID, or the
// default chat model when dataset_id is empty.
func resolveChatModelForDataset(ctx context.Context, deps Deps, datasetID string) (llm.ChatModel, error) {
	if datasetID != "" {
		ds, err := deps.Store.GetDataset(ctx, datasetID)
		if err != nil {
			return nil, mapStoreErr(err, "dataset")
		}
		return resolveChatModel(ctx, deps, ds)
	}
	if def, err := deps.Store.FindDefaultModel(ctx, model.ModelTypeChat); err == nil {
		return deps.LLM.ChatModel(def.ID)
	}
	return nil, model.BadRequest("no default chat model configured")
}

// ---------------------------------------------------------------------------
// QA service
// ---------------------------------------------------------------------------

// QAService answers questions using retrieval-augmented generation.
type QAService struct {
	deps   Deps
	search *SearchService
}

// QARequest mirrors the SDK QARequest.
type QARequest struct {
	Query               string
	DatasetID           string
	TopK                int
	RetrievalMode       string
	Stream              bool
	SimilarityThreshold float64
}

// QAResponse mirrors the SDK QAResponse.
type QAResponse struct {
	Answer  string               `json:"answer"`
	Context []model.SearchResult `json:"context"`
}

const qaSystemPrompt = `You are a precise question-answering assistant. Answer the user's question using ONLY the provided context. If the context does not contain the answer, say so. Cite source document titles when useful. Answer in the language of the question.`

// Ask retrieves context then generates an answer.
func (s *QAService) Ask(ctx context.Context, req *QARequest) (*QAResponse, error) {
	searchResp, err := s.search.Retrieve(ctx, &SearchRequest{
		Query:               req.Query,
		DatasetID:           req.DatasetID,
		TopK:                req.TopK,
		RetrievalMode:       req.RetrievalMode,
		SimilarityThreshold: req.SimilarityThreshold,
	})
	if err != nil {
		return nil, err
	}

	ds, err := s.deps.Store.GetDataset(ctx, req.DatasetID)
	if err != nil {
		return nil, mapStoreErr(err, "dataset")
	}
	chat, err := resolveChatModel(ctx, s.deps, ds)
	if err != nil {
		return nil, err
	}

	answer, err := chat.Chat(ctx, buildPrompt(req.Query, searchResp.Results, qaSystemPrompt))
	if err != nil {
		return nil, model.Internal(err)
	}
	return &QAResponse{Answer: answer, Context: searchResp.Results}, nil
}

// ---------------------------------------------------------------------------
// Generate service
// ---------------------------------------------------------------------------

// GenerateService generates answers from caller-provided context.
type GenerateService struct{ deps Deps }

// GenerateRequest mirrors the SDK GenerateRequest.
type GenerateRequest struct {
	Query     string
	Context   string
	DatasetID string
}

// GenerateResponse mirrors the SDK GenerateResponse.
type GenerateResponse struct {
	Answer string `json:"answer"`
}

const generateSystemPrompt = `You are a helpful assistant. Use the provided context to answer accurately. If the context is insufficient, say so.`

// Generate answers directly from the given context (no retrieval).
func (s *GenerateService) Generate(ctx context.Context, req *GenerateRequest) (*GenerateResponse, error) {
	if strings.TrimSpace(req.Query) == "" {
		return nil, model.BadRequest("query is required")
	}
	chat, err := resolveChatModelForDataset(ctx, s.deps, req.DatasetID)
	if err != nil {
		return nil, err
	}
	messages := []model.ChatMessage{{Role: "system", Content: generateSystemPrompt}}
	if strings.TrimSpace(req.Context) != "" {
		messages = append(messages, model.ChatMessage{
			Role:    "system",
			Content: "Context:\n" + req.Context,
		})
	}
	messages = append(messages, model.ChatMessage{Role: "user", Content: req.Query})

	answer, err := chat.Chat(ctx, llm.ChatRequest{Messages: messages})
	if err != nil {
		return nil, model.Internal(err)
	}
	return &GenerateResponse{Answer: answer}, nil
}

func buildPrompt(query string, results []model.SearchResult, system string) llm.ChatRequest {
	var sb strings.Builder
	for i, r := range results {
		section := ""
		if r.SectionTitle != "" {
			section = " / " + r.SectionTitle
		}
		fmt.Fprintf(&sb, "[%d] (doc: %s%s)\n%s\n\n", i+1, r.DocumentTitle, section, r.Content)
	}
	return llm.ChatRequest{Messages: []model.ChatMessage{
		{Role: "system", Content: system},
		{Role: "user", Content: "Context:\n" + sb.String() + "\nQuestion: " + query},
	}}
}
