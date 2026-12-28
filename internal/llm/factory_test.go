package llm

import (
	"context"
	"testing"

	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/store"
)

func newFactory(t *testing.T) (*FactoryImpl, store.Store) {
	t.Helper()
	st, err := store.NewGormStore(store.GormOptions{DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return NewFactory(st), st
}

func saveModel(t *testing.T, st store.Store, m *model.AIModel) {
	t.Helper()
	if err := st.SaveModel(context.Background(), m); err != nil {
		t.Fatal(err)
	}
}

func TestEmbedderRequiresEmbeddingType(t *testing.T) {
	f, st := newFactory(t)
	saveModel(t, st, &model.AIModel{
		ID: "m1", ModelType: model.ModelTypeChat,
		Config: model.AIModelConfig{APIKey: "k"},
	})
	if _, err := f.Embedder("m1"); err == nil {
		t.Fatal("expected type error for chat model as embedder")
	}
}

func TestEmbedderRequiresCredentials(t *testing.T) {
	f, st := newFactory(t)
	saveModel(t, st, &model.AIModel{
		ID: "m1", ModelType: model.ModelTypeEmbedding, // no api_key/api_base
	})
	if _, err := f.Embedder("m1"); err == nil {
		t.Fatal("expected credential error")
	}
}

func TestChatModelRequiresChatType(t *testing.T) {
	f, st := newFactory(t)
	saveModel(t, st, &model.AIModel{
		ID: "m1", ModelType: model.ModelTypeEmbedding,
		Config: model.AIModelConfig{APIKey: "k"},
	})
	if _, err := f.ChatModel("m1"); err == nil {
		t.Fatal("expected type error for embedding model as chat")
	}
}

func TestFactoryUnknownModel(t *testing.T) {
	f, _ := newFactory(t)
	if _, err := f.Embedder("missing"); err == nil {
		t.Fatal("expected not-found error")
	}
}

func TestEmbedderBuildsWithCredentials(t *testing.T) {
	f, st := newFactory(t)
	saveModel(t, st, &model.AIModel{
		ID: "m1", ModelType: model.ModelTypeEmbedding, ModelName: "emb",
		Config: model.AIModelConfig{APIKey: "k", APIBase: "https://api.example.com/v1"},
	})
	e, err := f.Embedder("m1")
	if err != nil {
		t.Fatal(err)
	}
	if e.Name() == "" {
		t.Error("empty embedder name")
	}
	// second call hits the cache
	e2, err := f.Embedder("m1")
	if err != nil || e2 != e {
		t.Error("embedder not cached")
	}
	f.Invalidate("m1")
	e3, err := f.Embedder("m1")
	if err != nil || e3 == e {
		t.Error("invalidate did not drop cache")
	}
}

func TestHasCredentials(t *testing.T) {
	if hasCredentials(&model.AIModel{}) {
		t.Error("empty config should have no credentials")
	}
	if !hasCredentials(&model.AIModel{Config: model.AIModelConfig{APIKey: "k"}}) {
		t.Error("api_key should count")
	}
	if !hasCredentials(&model.AIModel{Config: model.AIModelConfig{APIBase: "https://x"}}) {
		t.Error("api_base should count")
	}
}
