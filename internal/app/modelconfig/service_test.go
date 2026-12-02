package modelconfig

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"devplatform/internal/app/database"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := database.Open(t.TempDir())
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	if err := database.Migrate(db); err != nil {
		t.Fatalf("database.Migrate: %v", err)
	}
	db.Logger = logger.Discard
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// fakeStore is an in-memory SecretStore so tests can assert exactly which
// references were written and deleted.
type fakeStore struct{ values map[string]string }

func newFakeStore() *fakeStore { return &fakeStore{values: map[string]string{}} }

func (f *fakeStore) Set(_ context.Context, id, value string) error {
	f.values[id] = value
	return nil
}

func (f *fakeStore) Exists(_ context.Context, id string) (bool, error) {
	_, ok := f.values[id]
	return ok, nil
}

func (f *fakeStore) Delete(_ context.Context, id string) error {
	delete(f.values, id)
	return nil
}

func (f *fakeStore) Get(_ context.Context, id string) (string, error) {
	value, ok := f.values[id]
	if !ok {
		return "", errors.New("not found")
	}
	return value, nil
}

func newService(t *testing.T) (*Service, *fakeStore) {
	t.Helper()
	store := newFakeStore()
	return NewService(openTestDB(t), store), store
}

func TestCreateServiceWithAndWithoutKey(t *testing.T) {
	svc, store := newService(t)

	plain, err := svc.Create(ServiceInput{Name: "local", BaseURL: "http://localhost:11434/v1/", Enabled: true})
	if err != nil {
		t.Fatalf("Create without key: %v", err)
	}
	if plain.HasKey || plain.SecretRef != "" {
		t.Errorf("plain service = %+v, want no key", plain)
	}
	if plain.BaseURL != "http://localhost:11434/v1" {
		t.Errorf("BaseURL = %q, want the trailing slash trimmed", plain.BaseURL)
	}

	secured, err := svc.Create(ServiceInput{Name: "openai", BaseURL: "https://api.openai.com/v1", APIKey: "sk-secret", Enabled: true})
	if err != nil {
		t.Fatalf("Create with key: %v", err)
	}
	if !secured.HasKey || secured.SecretRef == "" {
		t.Errorf("secured service = %+v, want a key reference", secured)
	}
	if store.values[secured.SecretRef] != "sk-secret" {
		t.Errorf("stored secret = %q, want sk-secret", store.values[secured.SecretRef])
	}

	list, err := svc.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("List returned %d services, want 2", len(list))
	}
}

func TestUpdateServiceReplacesAndKeepsKey(t *testing.T) {
	svc, store := newService(t)

	created, err := svc.Create(ServiceInput{Name: "svc", BaseURL: "https://a.example/v1", APIKey: "old-key", Enabled: true})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	oldRef := created.SecretRef

	replaced, err := svc.Update(created.ID, ServiceInput{Name: "svc", BaseURL: "https://a.example/v1", APIKey: "new-key", Enabled: true})
	if err != nil {
		t.Fatalf("Update replace: %v", err)
	}
	if replaced.SecretRef == "" || replaced.SecretRef == oldRef {
		t.Errorf("replaced secretRef = %q, want a new non-empty reference", replaced.SecretRef)
	}
	if _, ok := store.values[oldRef]; ok {
		t.Errorf("old secret %q was not deleted", oldRef)
	}
	if store.values[replaced.SecretRef] != "new-key" {
		t.Errorf("new secret = %q, want new-key", store.values[replaced.SecretRef])
	}

	kept, err := svc.Update(created.ID, ServiceInput{Name: "svc", BaseURL: "https://a.example/v1", APIKey: "", Enabled: true})
	if err != nil {
		t.Fatalf("Update keep: %v", err)
	}
	if !kept.HasKey || kept.SecretRef == "" || kept.SecretRef != replaced.SecretRef {
		t.Errorf("kept service = %+v, want the stored key reference %q preserved", kept, replaced.SecretRef)
	}
	if store.values[kept.SecretRef] != "new-key" {
		t.Errorf("stored secret = %q, want new-key to survive a blank-key update", store.values[kept.SecretRef])
	}

	key, err := svc.ResolveKey(created.ID)
	if err != nil || key != "new-key" {
		t.Errorf("ResolveKey = %q, %v; want new-key", key, err)
	}
}

func TestDeleteServiceCascadesModelsAndKey(t *testing.T) {
	svc, store := newService(t)

	created, err := svc.Create(ServiceInput{Name: "svc", BaseURL: "https://a.example/v1", APIKey: "k", Enabled: true})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.AddModel(created.ID, ModelInput{ModelID: "m1", Name: "M1", SupportsText: true, Enabled: true}); err != nil {
		t.Fatalf("AddModel: %v", err)
	}

	if err := svc.Delete(created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := svc.List(); err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(store.values) != 0 {
		t.Errorf("secret store = %v, want empty after service delete", store.values)
	}
	if err := svc.Delete(created.ID); !errors.Is(err, ErrServiceNotFound) {
		t.Errorf("Delete unknown error = %v, want ErrServiceNotFound", err)
	}
}

func TestModelCRUDAndConflict(t *testing.T) {
	svc, _ := newService(t)

	created, err := svc.Create(ServiceInput{Name: "svc", BaseURL: "https://a.example/v1", Enabled: true})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	model, err := svc.AddModel(created.ID, ModelInput{
		ModelID: "gpt-4o", Name: "GPT-4o", SupportsText: true, SupportsImage: true,
		SupportsTools: true, ContextTokens: 128000, OutputTokens: 4096, Enabled: true,
	})
	if err != nil {
		t.Fatalf("AddModel: %v", err)
	}
	if !model.Usable {
		t.Error("model is not usable while enabled under an enabled service")
	}

	if _, err := svc.AddModel(created.ID, ModelInput{ModelID: "gpt-4o", Name: "dup", Enabled: true}); !errors.Is(err, ErrModelConflict) {
		t.Errorf("duplicate AddModel error = %v, want ErrModelConflict", err)
	}

	updated, err := svc.UpdateModel(model.ID, ModelInput{
		ModelID: "gpt-4o-mini", Name: "GPT-4o mini", SupportsText: true, Enabled: false,
	})
	if err != nil {
		t.Fatalf("UpdateModel: %v", err)
	}
	if updated.ModelID != "gpt-4o-mini" || updated.Enabled || updated.Usable {
		t.Errorf("updated model = %+v, want disabled gpt-4o-mini and not usable", updated)
	}

	if err := svc.DeleteModel(model.ID); err != nil {
		t.Fatalf("DeleteModel: %v", err)
	}
	if err := svc.DeleteModel(model.ID); !errors.Is(err, ErrModelNotFound) {
		t.Errorf("DeleteModel unknown error = %v, want ErrModelNotFound", err)
	}
}

func TestUsableReflectsServiceEnablement(t *testing.T) {
	svc, _ := newService(t)

	created, err := svc.Create(ServiceInput{Name: "svc", BaseURL: "https://a.example/v1", Enabled: true})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.AddModel(created.ID, ModelInput{ModelID: "m", Name: "M", Enabled: true}); err != nil {
		t.Fatalf("AddModel: %v", err)
	}

	if _, err := svc.Update(created.ID, ServiceInput{Name: "svc", BaseURL: "https://a.example/v1", APIKey: "", Enabled: false}); err != nil {
		t.Fatalf("disable service: %v", err)
	}
	list, err := svc.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list[0].Models[0].Usable {
		t.Error("model is usable under a disabled service")
	}
}

func TestInvalidInputsAreRejected(t *testing.T) {
	svc, _ := newService(t)

	for _, input := range []ServiceInput{
		{Name: "", BaseURL: "https://a.example/v1"},
		{Name: "svc", BaseURL: "ftp://a.example"},
		{Name: "svc", BaseURL: "not a url"},
	} {
		if _, err := svc.Create(input); !errors.Is(err, ErrInvalidService) {
			t.Errorf("Create(%+v) error = %v, want ErrInvalidService", input, err)
		}
	}

	created, _ := svc.Create(ServiceInput{Name: "svc", BaseURL: "https://a.example/v1", Enabled: true})
	if _, err := svc.AddModel(created.ID, ModelInput{ModelID: "", Name: "M", Enabled: true}); !errors.Is(err, ErrInvalidModel) {
		t.Errorf("empty model id error = %v, want ErrInvalidModel", err)
	}
	if _, err := svc.AddModel(created.ID, ModelInput{ModelID: "m", Name: "", Enabled: true}); !errors.Is(err, ErrInvalidModel) {
		t.Errorf("empty model name error = %v, want ErrInvalidModel", err)
	}
	if _, err := svc.AddModel(999, ModelInput{ModelID: "m", Name: "M", Enabled: true}); !errors.Is(err, ErrServiceNotFound) {
		t.Errorf("unknown service error = %v, want ErrServiceNotFound", err)
	}
}

func TestResolveKey(t *testing.T) {
	svc, _ := newService(t)

	created, _ := svc.Create(ServiceInput{Name: "svc", BaseURL: "https://a.example/v1", APIKey: "abc", Enabled: true})
	key, err := svc.ResolveKey(created.ID)
	if err != nil || key != "abc" {
		t.Errorf("ResolveKey = %q, %v; want abc", key, err)
	}
	plain, _ := svc.Create(ServiceInput{Name: "plain", BaseURL: "https://b.example/v1", Enabled: true})
	key, err = svc.ResolveKey(plain.ID)
	if err != nil || key != "" {
		t.Errorf("ResolveKey(plain) = %q, %v; want empty", key, err)
	}
}

func TestResolveModel(t *testing.T) {
	svc, store := newService(t)
	service, err := svc.Create(ServiceInput{
		Name: "openai", BaseURL: "https://api.example.com/v1", APIKey: "sk-secret", Enabled: true,
	})
	if err != nil {
		t.Fatalf("Create service: %v", err)
	}
	model, err := svc.AddModel(service.ID, ModelInput{
		ModelID: "gpt-test", Name: "GPT Test", SupportsText: true, SupportsImage: true, Enabled: true,
	})
	if err != nil {
		t.Fatalf("AddModel: %v", err)
	}

	resolved, err := svc.ResolveModel(model.ID)
	if err != nil {
		t.Fatalf("ResolveModel: %v", err)
	}
	if resolved.ModelID != "gpt-test" || resolved.BaseURL != "https://api.example.com/v1" {
		t.Errorf("resolved = %+v", resolved)
	}
	if resolved.APIKey != "sk-secret" {
		t.Errorf("APIKey = %q, want the stored key", resolved.APIKey)
	}
	if !resolved.SupportsImage {
		t.Error("SupportsImage = false, want true")
	}
	if store.values[service.SecretRef] != "sk-secret" {
		t.Error("secret store did not hold the key")
	}

	// A disabled model is unavailable.
	if _, err := svc.UpdateModel(model.ID, ModelInput{
		ModelID: "gpt-test", Name: "GPT Test", SupportsText: true, Enabled: false,
	}); err != nil {
		t.Fatalf("disable model: %v", err)
	}
	if _, err := svc.ResolveModel(model.ID); !errors.Is(err, ErrModelUnavailable) {
		t.Errorf("disabled model error = %v, want ErrModelUnavailable", err)
	}

	// A disabled service makes its models unavailable.
	if _, err := svc.UpdateModel(model.ID, ModelInput{
		ModelID: "gpt-test", Name: "GPT Test", SupportsText: true, Enabled: true,
	}); err != nil {
		t.Fatalf("re-enable model: %v", err)
	}
	if _, err := svc.Update(service.ID, ServiceInput{
		Name: "openai", BaseURL: "https://api.example.com/v1", Enabled: false,
	}); err != nil {
		t.Fatalf("disable service: %v", err)
	}
	if _, err := svc.ResolveModel(model.ID); !errors.Is(err, ErrModelUnavailable) {
		t.Errorf("disabled service error = %v, want ErrModelUnavailable", err)
	}

	// Unknown ids are reported as missing, not unavailable.
	if _, err := svc.ResolveModel(99999); !errors.Is(err, ErrModelNotFound) {
		t.Errorf("unknown model error = %v, want ErrModelNotFound", err)
	}
}

func TestEmbeddingModelIsolationAndResolution(t *testing.T) {
	svc, _ := newService(t)
	embedSvc, err := svc.Create(ServiceInput{
		Name: "local-embed", BaseURL: "http://127.0.0.1:8010/v1", Enabled: true,
	})
	if err != nil {
		t.Fatalf("Create embed service: %v", err)
	}
	llmModel, err := svc.AddModel(embedSvc.ID, ModelInput{
		ModelID: "qwen-chat", Name: "Qwen Chat", ModelType: ModelTypeLLM,
		SupportsText: true, SupportsTools: true, Dimensions: 512, Enabled: true,
	})
	if err != nil {
		t.Fatalf("AddModel llm: %v", err)
	}
	if llmModel.ModelType != ModelTypeLLM || llmModel.Dimensions != 0 {
		t.Fatalf("llm model = %+v, want modelType=llm and dimensions=0", llmModel)
	}

	embedModel, err := svc.AddModel(embedSvc.ID, ModelInput{
		ModelID: "bge-m3", Name: "BGE M3", ModelType: ModelTypeEmbedding,
		SupportsText: true, SupportsImage: true, SupportsTools: true,
		ContextTokens: 8192, OutputTokens: 1024, Dimensions: 1024, Enabled: true,
	})
	if err != nil {
		t.Fatalf("AddModel embedding: %v", err)
	}
	if embedModel.ModelType != ModelTypeEmbedding || embedModel.Dimensions != 1024 {
		t.Fatalf("embed model = %+v, want modelType=embedding and dimensions=1024", embedModel)
	}
	if embedModel.SupportsText || embedModel.SupportsImage || embedModel.SupportsTools || embedModel.OutputTokens != 0 {
		t.Fatalf("embedding model should strip chat flags/outputTokens, got %+v", embedModel)
	}

	// Re-read from DB via List() to verify zero-value booleans persisted properly.
	list, err := svc.List()
	if err != nil || len(list) != 1 || len(list[0].Models) != 2 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if list[0].Models[1].SupportsText {
		t.Fatalf("persisted embedding model should have supportsText=false, got %+v", list[0].Models[1])
	}

	// LLM resolvers must reject embedding models.
	if _, err := svc.ResolveModel(embedModel.ID); !errors.Is(err, ErrModelUnavailable) {
		t.Errorf("ResolveModel(embed) = %v, want ErrModelUnavailable", err)
	}
	if _, err := svc.ResolveModelByNameOrID("bge-m3"); !errors.Is(err, ErrModelNotFound) {
		t.Errorf("ResolveModelByNameOrID(bge-m3) = %v, want ErrModelNotFound", err)
	}

	// Embedding resolvers must reject LLM models and resolve embedding models.
	if _, err := svc.ResolveEmbeddingModel(llmModel.ID); !errors.Is(err, ErrModelUnavailable) {
		t.Errorf("ResolveEmbeddingModel(llm) = %v, want ErrModelUnavailable", err)
	}
	if _, err := svc.ResolveEmbeddingModelByNameOrID("qwen-chat"); !errors.Is(err, ErrModelNotFound) {
		t.Errorf("ResolveEmbeddingModelByNameOrID(qwen-chat) = %v, want ErrModelNotFound", err)
	}

	resolvedByID, err := svc.ResolveEmbeddingModel(embedModel.ID)
	if err != nil {
		t.Fatalf("ResolveEmbeddingModel: %v", err)
	}
	if resolvedByID.ModelID != "bge-m3" || resolvedByID.Dimensions != 1024 || resolvedByID.APIKey != "" {
		t.Fatalf("resolvedByID = %+v", resolvedByID)
	}
	resolvedByName, err := svc.ResolveEmbeddingModelByNameOrID("bge-m3")
	if err != nil || resolvedByName.ID != embedModel.ID {
		t.Fatalf("ResolveEmbeddingModelByNameOrID = (%+v, %v)", resolvedByName, err)
	}

	embeds, err := svc.ListEmbeddingModels()
	if err != nil || len(embeds) != 1 || embeds[0].ID != embedModel.ID {
		t.Fatalf("ListEmbeddingModels = (%+v, %v)", embeds, err)
	}

	// Invalid modelType or negative dimensions are rejected.
	if _, err := svc.AddModel(embedSvc.ID, ModelInput{ModelID: "bad", Name: "Bad", ModelType: "rerank", Enabled: true}); !errors.Is(err, ErrInvalidModel) {
		t.Errorf("invalid modelType error = %v, want ErrInvalidModel", err)
	}
	if _, err := svc.AddModel(embedSvc.ID, ModelInput{ModelID: "bad2", Name: "Bad2", ModelType: ModelTypeEmbedding, Dimensions: -1, Enabled: true}); !errors.Is(err, ErrInvalidModel) {
		t.Errorf("negative dimensions error = %v, want ErrInvalidModel", err)
	}
}
