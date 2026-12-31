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

// Retrieval modes.
const (
	modeStandard = "standard" // vector recall with the configured over-fetch
	modeDeep     = "deep"     // larger candidate pool; more recall, higher latency
)

// normalizeRetrievalMode maps the API's retrieval_mode to an internal
// mode; anything other than "deep" (including unknown values) is standard.
func normalizeRetrievalMode(mode string) string {
	if mode == modeDeep {
		return modeDeep
	}
	return modeStandard
}

// SearchRequest is a retrieval request.
type SearchRequest struct {
	Query               string
	DatasetID           string
	TopK                int
	RetrievalMode       string // standard | deep
	SimilarityThreshold float64
	Metadata            map[string]any
	Tags                []string
	ChatHistory         []model.ChatMessage
	MaxChunksPerDoc     int
}

// Retrieve embeds the query and searches the dataset index.
func (s *SearchService) Retrieve(ctx context.Context, req *SearchRequest) (*model.SearchResponse, error) {
	if strings.TrimSpace(req.Query) == "" {
		return nil, model.BadRequest("query is required")
	}
	ds, err := s.deps.Store.GetDataset(ctx, req.DatasetID)
	if err != nil {
		return nil, mapStoreErr(err, "dataset")
	}
	return s.retrieve(ctx, ds, req)
}

// retrieve performs the actual search against an already-loaded dataset.
// Callers that already resolved the dataset (e.g. QA) use this to avoid a
// second store round-trip.
func (s *SearchService) retrieve(ctx context.Context, ds *model.Dataset, req *SearchRequest) (*model.SearchResponse, error) {
	start := time.Now()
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
	// enough results. "deep" mode over-fetches more aggressively.
	multiplier := s.deps.SearchMultiplier
	if multiplier <= 0 {
		multiplier = 4
	}
	if normalizeRetrievalMode(req.RetrievalMode) == modeDeep {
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
	chunksByID := make(map[string]model.Chunk, len(chunks))
	for _, c := range chunks {
		chunksByID[c.ID] = c
	}
	// Iterate hits (Qdrant order = descending similarity), not chunks
	// (store order): truncating to topK must keep the most similar
	// candidates, whichever way the rows came back from the database.
	for _, h := range hits {
		if len(results) >= topK {
			break
		}
		c, ok := chunksByID[h.ChunkID]
		if !ok {
			continue // orphaned hit; skip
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
// model. It also returns the resolved model record so callers can inspect
// its configuration (e.g. thinking-mode support); the record is best-effort
// and may be nil.
func resolveChatModel(ctx context.Context, deps Deps, ds *model.Dataset) (*model.AIModel, llm.ChatModel, error) {
	if ds.AnalysisModelID != nil && *ds.AnalysisModelID != "" {
		if c, err := deps.LLM.ChatModel(*ds.AnalysisModelID); err == nil {
			return getModelOrNil(deps, *ds.AnalysisModelID), c, nil
		} else {
			deps.Logger.Warn("analysis model unavailable, falling back",
				"model_id", *ds.AnalysisModelID, "err", err)
		}
	}
	if def, err := deps.Store.FindDefaultModel(ctx, model.ModelTypeChat); err == nil {
		if c, err := deps.LLM.ChatModel(def.ID); err == nil {
			return getModelOrNil(deps, def.ID), c, nil
		}
	}
	return nil, nil, model.BadRequest("no chat model configured for this dataset")
}

// getModelOrNil loads a model record for configuration inspection; the
// client already resolved successfully, so a load failure is non-fatal.
func getModelOrNil(deps Deps, id string) *model.AIModel {
	m, err := deps.Store.GetModel(context.Background(), id)
	if err != nil {
		return nil
	}
	return m
}

// ---------------------------------------------------------------------------
// QA service
// ---------------------------------------------------------------------------

// QAService answers questions using retrieval-augmented generation.
type QAService struct {
	deps   Deps
	search *SearchService
}

// QARequest is a question-answering request.
type QARequest struct {
	Query               string
	DatasetID           string
	TopK                int
	RetrievalMode       string
	Stream              bool
	SimilarityThreshold float64
	// ChatHistory carries previous turns (user/assistant) for multi-turn
	// follow-up questions. When present, the latest query is rewritten
	// into a standalone retrieval query and the history is included in
	// the answer prompt. The service is stateless: the client owns the
	// conversation.
	ChatHistory []model.ChatMessage
}

// QAResponse is a question-answering response.
type QAResponse struct {
	Answer  string               `json:"answer"`
	Context []model.SearchResult `json:"context"`
	// SearchQuery is the query actually sent to retrieval; it differs
	// from the user's question when multi-turn rewriting kicked in.
	SearchQuery string `json:"search_query"`
	// Reasoning is the model's thinking text, when the model emits one.
	// Clients may echo it back in chat_history so the next turn's LLM
	// call sees the full previous reasoning.
	Reasoning string `json:"reasoning,omitempty"`
}

const qaSystemPrompt = `You are a precise question-answering assistant. Answer the user's question using ONLY the provided context. If the context does not contain the answer, say so. Cite source document titles when useful. Answer in the language of the question.`

// qaPrompt returns the configured answer system prompt, falling back to the
// built-in default when the config leaves it empty.
func (s *QAService) qaPrompt() string {
	if p := strings.TrimSpace(s.deps.QA.SystemPrompt); p != "" {
		return p
	}
	return qaSystemPrompt
}

// rewritePrompt returns the configured rewrite system prompt, falling back
// to the built-in default when the config leaves it empty.
func (s *QAService) rewritePrompt() string {
	if p := strings.TrimSpace(s.deps.QA.RewritePrompt); p != "" {
		return p
	}
	return rewriteSystemPrompt
}

// Ask retrieves context then generates an answer.
func (s *QAService) Ask(ctx context.Context, req *QARequest) (*QAResponse, error) {
	return s.ask(ctx, req, nil, nil)
}

// AskStream retrieves context then generates an answer, invoking onDelta
// with each answer chunk and onReasoning with each thinking chunk as they
// arrive (either may be nil). It streams when a callback is given and
// falls back to a blocking call otherwise.
func (s *QAService) AskStream(ctx context.Context, req *QARequest, onDelta func(string), onReasoning func(string)) (*QAResponse, error) {
	return s.ask(ctx, req, onDelta, onReasoning)
}

func (s *QAService) ask(ctx context.Context, req *QARequest, onDelta func(string), onReasoning func(string)) (*QAResponse, error) {
	if strings.TrimSpace(req.Query) == "" {
		return nil, model.BadRequest("query is required")
	}
	ds, err := s.deps.Store.GetDataset(ctx, req.DatasetID)
	if err != nil {
		return nil, mapStoreErr(err, "dataset")
	}
	chatModel, chat, err := resolveChatModel(ctx, s.deps, ds)
	if err != nil {
		return nil, err
	}

	// Multi-turn: rewrite the follow-up into a standalone retrieval query
	// so embedding search sees pronoun-free, self-contained text. Rewrite
	// failures degrade to the raw query rather than failing the request.
	// A history whose only entry mirrors the current query (some clients
	// echo it back) must not trigger a pointless rewrite.
	chatHistory := req.ChatHistory
	if len(chatHistory) == 1 && chatHistory[0].Role == "user" &&
		strings.TrimSpace(chatHistory[0].Content) == strings.TrimSpace(req.Query) {
		chatHistory = nil
	}
	searchQuery := req.Query
	if len(chatHistory) > 0 {
		rewritten, err := rewriteQuery(ctx, chat, s.rewritePrompt(), chatHistory, req.Query, rewriteExtra(chatModel))
		if err != nil {
			s.deps.Logger.Warn("qa: query rewrite failed, using raw query",
				"dataset_id", ds.ID, "err", err)
		} else {
			searchQuery = rewritten
		}
	}

	// Single dataset resolution shared by retrieval and chat-model lookup.
	searchResp, err := s.search.retrieve(ctx, ds, &SearchRequest{
		Query:               searchQuery,
		DatasetID:           ds.ID,
		TopK:                req.TopK,
		RetrievalMode:       req.RetrievalMode,
		SimilarityThreshold: req.SimilarityThreshold,
	})
	if err != nil {
		return nil, err
	}

	prompt := buildQAPrompt(req.Query, searchResp.Results, s.qaPrompt(), chatHistory)
	var result *llm.ChatResult
	if onDelta != nil || onReasoning != nil {
		result, err = chat.ChatStream(ctx, prompt, onDelta, onReasoning)
	} else {
		result, err = chat.Chat(ctx, prompt)
	}
	if err != nil {
		return nil, model.Internal(err)
	}
	return &QAResponse{
		Answer:      result.Content,
		Reasoning:   result.Reasoning,
		Context:     searchResp.Results,
		SearchQuery: searchQuery,
	}, nil
}

// maxHistoryMessages caps how many conversation turns are kept for the
// query rewrite, bounding its prompt on long conversations. The answer
// prompt is not capped (see sanitizeHistory).
const maxHistoryMessages = 20

const rewriteSystemPrompt = `You are a query rewriter for a retrieval system. Given the conversation history, rewrite the user's latest message into a standalone search query that makes sense without the conversation (resolve pronouns and references). Output ONLY the rewritten query, nothing else.`

// Token caps for the rewrite completion when the model defines no
// max_tokens of its own. Reasoning tokens count against max_tokens on
// most providers, so the thinking-possible budget leaves headroom for
// a short thinking trace plus the query itself.
const (
	maxRewriteTokens         = 256  // thinking definitely off
	maxRewriteThinkingTokens = 1024 // thinking may be on
)

// maxRewriteQueryRunes bounds the rewritten query used for retrieval;
// overly long "queries" dilute the embedding and degrade recall.
const maxRewriteQueryRunes = 500

// rewriteExtra builds per-call overrides for the query-rewrite call:
//
//   - thinking mode is driven solely by RewriteThinking: set means send
//     that value, unset means send nothing and let the provider default
//     apply. Independent of EnableThinking, which governs regular calls.
//   - a token cap is added unless the model defines its own max_tokens,
//     so a chatty model cannot produce a novel instead of a query. The
//     cap depends on whether thinking is definitely off: reasoning tokens
//     share the completion budget, so a thinking-enabled rewrite gets a
//     larger one.
func rewriteExtra(m *model.AIModel) map[string]any {
	extra := map[string]any{}
	thinkingOff := false
	if m != nil {
		switch {
		case m.Config.RewriteThinking != nil:
			extra["enable_thinking"] = *m.Config.RewriteThinking
			thinkingOff = !*m.Config.RewriteThinking
		case m.Config.EnableThinking != nil:
			// Not sent (rewrite must not override it), but it tells us
			// whether the inherited mode can think.
			thinkingOff = !*m.Config.EnableThinking
		}
		if m.Config.MaxTokens != nil {
			return extra // model's own cap wins
		}
	}
	if thinkingOff {
		extra["max_tokens"] = maxRewriteTokens
	} else {
		extra["max_tokens"] = maxRewriteThinkingTokens
	}
	return extra
}

// rewriteQuery asks the chat model to turn a follow-up question into a
// standalone retrieval query using the conversation history.
func rewriteQuery(ctx context.Context, chat llm.ChatModel, systemPrompt string, history []model.ChatMessage, query string, extra map[string]any) (string, error) {
	msgs := []model.ChatMessage{{Role: "system", Content: systemPrompt}}
	msgs = append(msgs, capHistory(sanitizeHistory(history))...)
	msgs = append(msgs, model.ChatMessage{Role: "user", Content: query})

	res, err := chat.Chat(ctx, llm.ChatRequest{Messages: msgs, Extra: extra})
	if err != nil {
		return "", err
	}
	out := sanitizeRewrite(res.Content)
	if out == "" {
		return "", fmt.Errorf("rewriter returned an empty query")
	}
	return out, nil
}

// sanitizeRewrite normalizes a raw rewrite completion: strips surrounding
// quotes models like to add, drops a leading label some models emit
// ("Rewritten query: ..."), and hard-caps the length so an over-long
// completion can never poison the retrieval embedding.
func sanitizeRewrite(raw string) string {
	out := strings.TrimSpace(raw)
	// Single-line rewrites only: a multiline completion means the model
	// went off-script; its first line is the closest thing to a query.
	if i := strings.IndexAny(out, "\r\n"); i >= 0 {
		out = strings.TrimSpace(out[:i])
	}
	out = strings.Trim(out, "\"'“”‘’`「」")
	for _, label := range []string{"Rewritten query:", "查询:", "改写后的查询:"} {
		if rest, ok := cutFoldPrefix(out, label); ok {
			out = rest
			break
		}
	}
	if r := []rune(out); len(r) > maxRewriteQueryRunes {
		out = string(r[:maxRewriteQueryRunes])
	}
	return strings.TrimSpace(out)
}

// cutFoldPrefix removes a case-insensitive prefix, returning false when
// the string does not carry it.
func cutFoldPrefix(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return strings.TrimSpace(s[len(prefix):]), true
	}
	return "", false
}

// sanitizeHistory keeps only non-empty user/assistant turns. It does not
// cap the count: the answer prompt includes the full conversation so the
// system+history prefix grows append-only, keeping it cacheable on the
// provider side.
func sanitizeHistory(history []model.ChatMessage) []model.ChatMessage {
	out := make([]model.ChatMessage, 0, len(history))
	for _, m := range history {
		if (m.Role != "user" && m.Role != "assistant") || strings.TrimSpace(m.Content) == "" {
			continue
		}
		out = append(out, m)
	}
	return out
}

// capHistory keeps only the most recent maxHistoryMessages entries. Used by
// the query-rewrite path, where a long history adds cost without helping a
// one-shot rewrite.
func capHistory(history []model.ChatMessage) []model.ChatMessage {
	if len(history) <= maxHistoryMessages {
		return history
	}
	return history[len(history)-maxHistoryMessages:]
}

// buildQAPrompt assembles the answer prompt: system instructions, the
// sanitized conversation history (multi-turn), the retrieved context as its
// own message, and the raw question as the final user message.
//
// The layout keeps the prompt prefix cache-friendly: history turns are
// verbatim user/assistant messages — exactly what clients echo back in
// chat_history — so system + history forms a stable, append-only prefix
// across turns. Folding context into the question message instead would
// make every history user message differ from what the client returns,
// defeating provider-side prefix caching.
func buildQAPrompt(query string, results []model.SearchResult, system string, history []model.ChatMessage) llm.ChatRequest {
	var sb strings.Builder
	for i, r := range results {
		section := ""
		if r.SectionTitle != "" {
			section = " / " + r.SectionTitle
		}
		fmt.Fprintf(&sb, "[%d] (doc: %s%s)\n%s\n\n", i+1, r.DocumentTitle, section, r.Content)
	}
	msgs := []model.ChatMessage{{Role: "system", Content: system}}
	msgs = append(msgs, sanitizeHistory(history)...)
	if sb.Len() > 0 {
		msgs = append(msgs, model.ChatMessage{Role: "user", Content: "Context:\n" + sb.String()})
	}
	msgs = append(msgs, model.ChatMessage{Role: "user", Content: query})
	return llm.ChatRequest{Messages: msgs}
}
