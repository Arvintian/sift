package llm

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/store"
)

// FactoryImpl resolves model IDs to cached provider clients.
type FactoryImpl struct {
	store store.Store
	mutex sync.Mutex

	embedders map[string]Embedder
	chats     map[string]ChatModel
}

// NewFactory creates a provider factory.
func NewFactory(st store.Store) *FactoryImpl {
	return &FactoryImpl{
		store:     st,
		embedders: map[string]Embedder{},
		chats:     map[string]ChatModel{},
	}
}

// Embedder returns the embedder for a model ID.
func (f *FactoryImpl) Embedder(modelID string) (Embedder, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if e, ok := f.embedders[modelID]; ok {
		return e, nil
	}
	m, err := f.store.GetModel(context.Background(), modelID)
	if err != nil {
		return nil, err
	}
	e, err := f.buildEmbedder(m)
	if err != nil {
		return nil, err
	}
	f.embedders[modelID] = e
	return e, nil
}

// ChatModel returns the chat model for a model ID.
func (f *FactoryImpl) ChatModel(modelID string) (ChatModel, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if c, ok := f.chats[modelID]; ok {
		return c, nil
	}
	m, err := f.store.GetModel(context.Background(), modelID)
	if err != nil {
		return nil, err
	}
	c, err := f.buildChat(m)
	if err != nil {
		return nil, err
	}
	f.chats[modelID] = c
	return c, nil
}

func (f *FactoryImpl) buildEmbedder(m *model.AIModel) (Embedder, error) {
	if m.ModelType != model.ModelTypeEmbedding {
		return nil, fmt.Errorf("model %s is not an embedding model", m.ID)
	}
	if !hasCredentials(m) {
		return nil, fmt.Errorf("model %s has no api_key/api_base configured", m.ID)
	}
	return newOpenAIEmbedder(m, timeoutOf(m)), nil
}

func (f *FactoryImpl) buildChat(m *model.AIModel) (ChatModel, error) {
	if m.ModelType != model.ModelTypeChat {
		return nil, fmt.Errorf("model %s is not a chat model", m.ID)
	}
	if !hasCredentials(m) {
		return nil, fmt.Errorf("model %s has no api_key/api_base configured", m.ID)
	}
	return newOpenAIEmbedder(m, timeoutOf(m)), nil // same transport implements ChatModel
}

// hasCredentials reports whether a model carries provider connection info.
func hasCredentials(m *model.AIModel) bool {
	return m.Config.APIKey != "" || m.Config.APIBase != ""
}

func timeoutOf(m *model.AIModel) time.Duration {
	if m.Config.Timeout > 0 {
		return time.Duration(m.Config.Timeout) * time.Second
	}
	return 60 * time.Second
}

// Check validates a provider configuration without persisting it.
func (f *FactoryImpl) Check(ctx context.Context, modelType, modelName string, cfg model.AIModelConfig) error {
	return checkOpenAI(ctx, modelType, modelName, cfg)
}

// Invalidate drops cached clients (call after model updates).
func (f *FactoryImpl) Invalidate(modelID string) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	delete(f.embedders, modelID)
	delete(f.chats, modelID)
}
