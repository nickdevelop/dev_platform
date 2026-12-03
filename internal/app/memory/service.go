package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"devplatform/internal/app/database"
	"devplatform/internal/app/modelconfig"
	"devplatform/internal/core/agents"
)

const (
	extractQueueSize   = 64
	maxRecallRunes     = 2400
	defaultRecallLimit = 5
)

type cachedVec struct {
	model string
	dim   int
	vec   []float32
}

// Service manages long-term memories, hybrid recall, embedding indexing, and
// asynchronous turn memory extraction.
type Service struct {
	repo      *Repository
	embedder  EmbeddingResolver
	llms      LLMResolver
	projects  ProjectResolver
	completer Completer
	http      *http.Client
	now       func() time.Time

	vecMu    sync.RWMutex
	vecCache map[uint]cachedVec

	extractCh chan ExtractRequest
	baseCtx   context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once
}

// Option customizes memory.Service.
type Option func(*Service)

// WithEmbeddingResolver injects the platform embedding model resolver.
func WithEmbeddingResolver(r EmbeddingResolver) Option {
	return func(s *Service) { s.embedder = r }
}

// WithLLMResolver injects the platform LLM resolver for async memory extraction.
func WithLLMResolver(r LLMResolver) Option {
	return func(s *Service) { s.llms = r }
}

// WithProjectResolver injects project path/name resolution.
func WithProjectResolver(r ProjectResolver) Option {
	return func(s *Service) { s.projects = r }
}

// WithCompleter overrides the single-shot LLM completer used for extraction.
func WithCompleter(c Completer) Option {
	return func(s *Service) { s.completer = c }
}

// WithHTTPClient overrides the HTTP client used for embedding and completion calls.
func WithHTTPClient(c *http.Client) Option {
	return func(s *Service) { s.http = c }
}

// NewService constructs a memory Service and starts its bounded extraction worker.
func NewService(db *gorm.DB, opts ...Option) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		repo:      NewRepository(db),
		http:      &http.Client{Timeout: 30 * time.Second},
		now:       func() time.Time { return time.Now().UTC() },
		vecCache:  make(map[uint]cachedVec),
		extractCh: make(chan ExtractRequest, extractQueueSize),
		baseCtx:   ctx,
		cancel:    cancel,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if s.completer == nil {
		s.completer = &openAICompleter{client: s.http}
	}
	s.wg.Add(1)
	go s.runExtractWorker()
	return s
}

// Close gracefully drains/stops the background extraction worker.
func (s *Service) Close() {
	s.closeOnce.Do(func() {
		s.cancel()
		s.wg.Wait()
	})
}

// GetPolicy returns the current memory policy configuration.
func (s *Service) GetPolicy() (PolicyConfig, error) {
	return s.repo.GetPolicy()
}

// UpdatePolicy validates and persists the memory policy configuration.
func (s *Service) UpdatePolicy(cfg PolicyConfig) (PolicyConfig, error) {
	if cfg.RecallTopK < 0 || cfg.RecallTopK > 50 {
		return PolicyConfig{}, fmt.Errorf("%w: recallTopK must be between 0 and 50", ErrInvalidPolicy)
	}
	if cfg.RecallMinScore < 0 || cfg.RecallMinScore > 1 {
		return PolicyConfig{}, fmt.Errorf("%w: recallMinScore must be between 0 and 1", ErrInvalidPolicy)
	}
	return s.repo.SavePolicy(cfg)
}

func normalizePolicy(cfg PolicyConfig) PolicyConfig {
	if cfg.RecallTopK <= 0 {
		cfg.RecallTopK = defaultRecallLimit
	}
	if cfg.RecallMinScore <= 0 {
		cfg.RecallMinScore = 0.22
	}
	return cfg
}

// List returns paginated memories matching query.
func (s *Service) List(q ListQuery) ([]MemoryDTO, int, error) {
	rows, total, err := s.repo.List(q)
	if err != nil {
		return nil, 0, err
	}
	out := make([]MemoryDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, s.toDTO(row))
	}
	return out, total, nil
}

// Get returns a single memory entry by ID.
func (s *Service) Get(id uint) (MemoryDTO, error) {
	row, err := s.repo.Get(id)
	if err != nil {
		return MemoryDTO{}, err
	}
	return s.toDTO(row), nil
}

// Create validates, redacts secrets, optionally embeds, and saves a memory entry.
// If DedupKey is set and already exists in the same (scope, projectID), updates it idempotently.
func (s *Service) Create(ctx context.Context, input CreateInput) (MemoryDTO, error) {
	scope, projectID, err := s.resolveScope(input.Scope, input.ProjectID, input.WorkspacePath)
	if err != nil {
		return MemoryDTO{}, err
	}
	category := normalizeCategory(input.Category)
	title := sanitizeText(input.Title)
	content := sanitizeText(input.Content)
	if content == "" {
		return MemoryDTO{}, fmt.Errorf("%w: content is required", ErrInvalidMemory)
	}
	if title == "" {
		title = deriveTitle(content)
	}
	importance := clampImportance(input.Importance)
	source := normalizeSource(input.Source)
	tags := normalizeTags(input.Tags)
	dedupKey := strings.TrimSpace(input.DedupKey)

	if dedupKey != "" {
		if existing, found, err := s.repo.FindByDedupKey(scope, projectID, dedupKey); err == nil && found {
			hasTags := len(tags) > 0
			return s.Update(ctx, existing.ID, UpdateInput{
				Category:   &category,
				Title:      &title,
				Content:    &content,
				Tags:       tags,
				HasTags:    hasTags,
				Importance: &importance,
			})
		}
	}

	tagsJSON, _ := json.Marshal(tags)
	row := database.Memory{
		Scope:           scope,
		ProjectID:       projectID,
		Category:        category,
		Title:           title,
		Content:         content,
		Tags:            string(tagsJSON),
		Importance:      importance,
		Source:          source,
		SourceSessionID: strings.TrimSpace(input.SourceSessionID),
		DedupKey:        dedupKey,
	}

	s.attachEmbedding(ctx, &row)

	if err := s.repo.Create(&row); err != nil {
		return MemoryDTO{}, err
	}
	s.cacheVector(row)
	return s.toDTO(row), nil
}

// Update modifies an existing memory entry and refreshes its embedding when text changes.
func (s *Service) Update(ctx context.Context, id uint, input UpdateInput) (MemoryDTO, error) {
	row, err := s.repo.Get(id)
	if err != nil {
		return MemoryDTO{}, err
	}

	textChanged := false
	if input.Scope != nil || input.ProjectID != nil {
		nextScope := row.Scope
		if input.Scope != nil {
			nextScope = *input.Scope
		}
		nextProject := row.ProjectID
		if input.ProjectID != nil {
			nextProject = *input.ProjectID
		}
		scope, projectID, err := s.resolveScope(nextScope, nextProject, "")
		if err != nil {
			return MemoryDTO{}, err
		}
		row.Scope = scope
		row.ProjectID = projectID
	}
	if input.Category != nil {
		row.Category = normalizeCategory(*input.Category)
	}
	if input.Title != nil {
		t := sanitizeText(*input.Title)
		if t != "" && t != row.Title {
			row.Title = t
			textChanged = true
		}
	}
	if input.Content != nil {
		c := sanitizeText(*input.Content)
		if c == "" {
			return MemoryDTO{}, fmt.Errorf("%w: content cannot be empty", ErrInvalidMemory)
		}
		if c != row.Content {
			row.Content = c
			textChanged = true
		}
	}
	if input.HasTags || input.Tags != nil {
		tags := normalizeTags(input.Tags)
		raw, _ := json.Marshal(tags)
		row.Tags = string(raw)
		textChanged = true
	}
	if input.Importance != nil {
		row.Importance = clampImportance(*input.Importance)
	}

	if textChanged {
		s.attachEmbedding(ctx, &row)
	}
	if err := s.repo.Update(&row); err != nil {
		return MemoryDTO{}, err
	}
	s.cacheVector(row)
	return s.toDTO(row), nil
}

// Delete removes a memory entry and evicts its vector cache.
func (s *Service) Delete(id uint) error {
	if err := s.repo.Delete(id); err != nil {
		return err
	}
	s.vecMu.Lock()
	delete(s.vecCache, id)
	s.vecMu.Unlock()
	return nil
}

// Search performs hybrid (vector + keyword + recency/importance) search, falling back
// cleanly to keyword-only scoring when no embedding model is configured.
func (s *Service) Search(ctx context.Context, q SearchQuery) ([]SearchResult, error) {
	projectID := q.ProjectID
	if projectID == 0 && strings.TrimSpace(q.WorkspacePath) != "" && s.projects != nil {
		if pid, _, ok := s.projects.ResolveProjectByPath(q.WorkspacePath); ok {
			projectID = pid
		}
	}
	scope := strings.ToLower(strings.TrimSpace(q.Scope))
	if scope == "" {
		scope = ScopeAll
	}
	if scope != ScopeAll && scope != ScopeGlobal && scope != ScopeProject {
		scope = ScopeAll
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultRecallLimit
	}
	if limit > 30 {
		limit = 30
	}

	rows, err := s.repo.LoadCandidates(scope, projectID, q.Category)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []SearchResult{}, nil
	}

	queryText := strings.TrimSpace(q.Query)
	if queryText == "" {
		// Without query, return top entries ordered by importance & recency.
		if len(rows) > limit {
			rows = rows[:limit]
		}
		out := make([]SearchResult, 0, len(rows))
		for _, r := range rows {
			out = append(out, SearchResult{
				Memory:      s.toDTO(r),
				Score:       boostScore(r.Importance, r.LastUsedAt, r.UpdatedAt, s.now()),
				MatchReason: "recent",
			})
		}
		return out, nil
	}

	queryTokens := tokenize(queryText)
	var queryVec []float32
	var embedModelID string
	if endpoint, ok := s.configuredEmbeddingEndpoint(); ok {
		if vec, err := callEmbeddingEndpoint(ctx, s.http, endpoint, queryText); err == nil && len(vec) > 0 {
			queryVec = vec
			embedModelID = endpoint.ModelID
		}
	}

	now := s.now()
	scored := make([]SearchResult, 0, len(rows))
	for _, row := range rows {
		txtScore := scoreText(queryText, queryTokens, row.Title, row.Tags, row.Content)
		boost := boostScore(row.Importance, row.LastUsedAt, row.UpdatedAt, now)

		vec := s.vectorForRow(row)
		var vecScore float64
		hasVec := len(queryVec) > 0 && len(vec) == len(queryVec) && (row.EmbeddingModel == "" || row.EmbeddingModel == embedModelID)
		if hasVec {
			vecScore = cosineSimilarity(queryVec, vec)
		}

		var finalScore float64
		var reason string
		switch {
		case hasVec && txtScore > 0:
			finalScore = 0.65*vecScore + 0.25*txtScore + 0.10*boost
			reason = "hybrid"
		case hasVec:
			finalScore = 0.72*vecScore + 0.10*boost
			reason = "vector"
		default:
			if txtScore == 0 {
				continue
			}
			finalScore = 0.85*txtScore + 0.15*boost
			reason = "keyword"
		}

		if q.MinScore > 0 && finalScore < q.MinScore {
			continue
		}
		scored = append(scored, SearchResult{
			Memory:      s.toDTO(row),
			Score:       finalScore,
			MatchReason: reason,
		})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].Score == scored[j].Score {
			return scored[i].Memory.UpdatedAt.After(scored[j].Memory.UpdatedAt)
		}
		return scored[i].Score > scored[j].Score
	})
	if len(scored) > limit {
		scored = scored[:limit]
	}
	return scored, nil
}

// RecallForPrompt retrieves top relevant memories for automatic system-context injection.
func (s *Service) RecallForPrompt(ctx context.Context, projectID uint, workspacePath, query string) (string, []SearchResult, error) {
	policy, err := s.repo.GetPolicy()
	if err != nil {
		return "", nil, err
	}
	if !policy.Enabled || !policy.AutoRecall || strings.TrimSpace(query) == "" {
		return "", nil, nil
	}
	results, err := s.Search(ctx, SearchQuery{
		Query:         query,
		Scope:         ScopeAll,
		ProjectID:     projectID,
		WorkspacePath: workspacePath,
		Limit:         policy.RecallTopK,
		MinScore:      policy.RecallMinScore,
	})
	if err != nil || len(results) == 0 {
		return "", results, err
	}

	hitIDs := make([]uint, 0, len(results))
	var b strings.Builder
	b.WriteString("<recalled_memories>\n")
	b.WriteString("以下是平台根据当前任务自动召回的长期记忆（仅供参考，若与最新代码事实冲突以代码为准）：\n")
	for _, item := range results {
		scopeLabel := "全局"
		if item.Memory.Scope == ScopeProject {
			if item.Memory.ProjectName != "" {
				scopeLabel = "项目:" + item.Memory.ProjectName
			} else {
				scopeLabel = "项目"
			}
		}
		line := fmt.Sprintf("- [#%d][%s/%s] %s：%s\n",
			item.Memory.ID, scopeLabel, item.Memory.Category, item.Memory.Title, item.Memory.Content)
		if len([]rune(b.String()))+len([]rune(line)) > maxRecallRunes {
			break
		}
		b.WriteString(line)
		hitIDs = append(hitIDs, item.Memory.ID)
	}
	b.WriteString("</recalled_memories>")

	if len(hitIDs) > 0 {
		s.repo.RecordHits(hitIDs, s.now())
	}
	return b.String(), results, nil
}

// ReindexEmbeddings recomputes embedding vectors for every stored memory using the
// currently configured embedding model.
func (s *Service) ReindexEmbeddings(ctx context.Context) (ReindexResult, error) {
	endpoint, ok := s.configuredEmbeddingEndpoint()
	if !ok {
		return ReindexResult{}, fmt.Errorf("%w: no embedding model configured in memory policy", ErrInvalidPolicy)
	}
	rows, err := s.repo.ListAll()
	if err != nil {
		return ReindexResult{}, err
	}
	res := ReindexResult{Total: len(rows)}
	for i := range rows {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		input := embeddingDocument(rows[i].Title, rows[i].Tags, rows[i].Content)
		vec, err := callEmbeddingEndpoint(ctx, s.http, endpoint, input)
		if err != nil {
			res.Failed++
			continue
		}
		rows[i].EmbeddingModel = endpoint.ModelID
		rows[i].EmbeddingDim = len(vec)
		rows[i].EmbeddingVec = encodeFloat32s(vec)
		if err := s.repo.Update(&rows[i]); err != nil {
			res.Failed++
			continue
		}
		s.cacheVector(rows[i])
		res.Updated++
	}
	return res, nil
}

// EnqueueExtract queues a completed turn for background memory extraction if enabled.
// Non-blocking: drops when the queue is full to protect main turn throughput.
func (s *Service) EnqueueExtract(req ExtractRequest) {
	if strings.TrimSpace(req.UserText) == "" || strings.TrimSpace(req.AssistantText) == "" {
		return
	}
	policy, err := s.repo.GetPolicy()
	if err != nil || !policy.Enabled || !policy.AutoExtract || policy.ExtractModelID == 0 {
		return
	}
	select {
	case s.extractCh <- req:
	default:
		log.Printf("memory: extract queue full, dropping turn from session %s", req.SessionID)
	}
}

func (s *Service) runExtractWorker() {
	defer s.wg.Done()
	for {
		select {
		case <-s.baseCtx.Done():
			return
		case req := <-s.extractCh:
			ctx, cancel := context.WithTimeout(s.baseCtx, 45*time.Second)
			if err := s.processExtract(ctx, req); err != nil {
				log.Printf("memory: auto-extract (%s): %v", req.SessionID, err)
			}
			cancel()
		}
	}
}

type extractedItem struct {
	Scope      string   `json:"scope"`
	Category   string   `json:"category"`
	Title      string   `json:"title"`
	Content    string   `json:"content"`
	Tags       []string `json:"tags"`
	Importance int      `json:"importance"`
	DedupKey   string   `json:"dedupKey"`
}

func (s *Service) processExtract(ctx context.Context, req ExtractRequest) error {
	policy, err := s.repo.GetPolicy()
	if err != nil || !policy.Enabled || !policy.AutoExtract || policy.ExtractModelID == 0 {
		return nil
	}
	if s.llms == nil || s.completer == nil {
		return nil
	}
	model, err := s.llms.ResolveModel(policy.ExtractModelID)
	if err != nil {
		return err
	}

	projectID := req.ProjectID
	if projectID == 0 && strings.TrimSpace(req.WorkspacePath) != "" && s.projects != nil {
		if pid, _, ok := s.projects.ResolveProjectByPath(req.WorkspacePath); ok {
			projectID = pid
		}
	}

	sysPrompt := "你是研发平台的记忆提炼助手。请从下面的单轮对话中提取【值得跨会话长期保留】的事实：用户偏好、项目架构约定、关键决策、踩坑经验。" +
		"一次性寒暄、临时调试过程、代码原文片段不要提取。" +
		"只输出 JSON 数组，无值得保留的内容时输出 []。每项格式：" +
		`{"scope":"global|project","category":"preference|fact|decision|experience","title":"不超过20字摘要","content":"完整精炼记忆内容","tags":["标签"],"importance":3,"dedupKey":"稳定短标识如pref:package-manager"}`

	userText := sanitizeText(req.UserText)
	asstText := sanitizeText(req.AssistantText)
	if len([]rune(userText)) > 1500 {
		userText = string([]rune(userText)[:1500])
	}
	if len([]rune(asstText)) > 2500 {
		asstText = string([]rune(asstText)[:2500])
	}
	userPrompt := fmt.Sprintf("ProjectID: %d\n用户消息：\n%s\n\n助手回复：\n%s", projectID, userText, asstText)

	raw, err := s.completer.Complete(ctx, model.BaseURL, model.APIKey, model.ModelID, sysPrompt, userPrompt, 800)
	if err != nil {
		return err
	}
	items := parseExtractedItems(raw)
	for _, item := range items {
		if strings.TrimSpace(item.Content) == "" {
			continue
		}
		scope := item.Scope
		if projectID == 0 {
			scope = ScopeGlobal
		}
		_, _ = s.Create(ctx, CreateInput{
			Scope:           scope,
			ProjectID:       projectID,
			Category:        item.Category,
			Title:           item.Title,
			Content:         item.Content,
			Tags:            item.Tags,
			Importance:      item.Importance,
			Source:          SourceAutoExtract,
			SourceSessionID: req.SessionID,
			DedupKey:        item.DedupKey,
		})
	}
	return nil
}

func parseExtractedItems(raw string) []extractedItem {
	cleaned := strings.TrimSpace(raw)
	if idx := strings.Index(cleaned, "["); idx >= 0 {
		if end := strings.LastIndex(cleaned, "]"); end > idx {
			cleaned = cleaned[idx : end+1]
		}
	}
	var items []extractedItem
	if err := json.Unmarshal([]byte(cleaned), &items); err != nil {
		return nil
	}
	if len(items) > 5 {
		items = items[:5]
	}
	return items
}

func (s *Service) configuredEmbeddingEndpoint() (modelconfig.ResolvedEmbeddingModel, bool) {
	if s.embedder == nil {
		return modelconfig.ResolvedEmbeddingModel{}, false
	}
	policy, err := s.repo.GetPolicy()
	if err != nil || !policy.Enabled || policy.EmbeddingModelID == 0 {
		return modelconfig.ResolvedEmbeddingModel{}, false
	}
	ep, err := s.embedder.ResolveEmbeddingModel(policy.EmbeddingModelID)
	if err != nil {
		return modelconfig.ResolvedEmbeddingModel{}, false
	}
	return ep, true
}

func (s *Service) attachEmbedding(ctx context.Context, row *database.Memory) {
	endpoint, ok := s.configuredEmbeddingEndpoint()
	if !ok {
		return
	}
	embedCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	vec, err := callEmbeddingEndpoint(embedCtx, s.http, endpoint, embeddingDocument(row.Title, row.Tags, row.Content))
	if err != nil {
		log.Printf("memory: generate embedding failed (fallback to keyword): %v", err)
		return
	}
	row.EmbeddingModel = endpoint.ModelID
	row.EmbeddingDim = len(vec)
	row.EmbeddingVec = encodeFloat32s(vec)
}

func (s *Service) cacheVector(row database.Memory) {
	vec := decodeFloat32s(row.EmbeddingVec)
	if len(vec) == 0 {
		return
	}
	s.vecMu.Lock()
	s.vecCache[row.ID] = cachedVec{
		model: row.EmbeddingModel,
		dim:   row.EmbeddingDim,
		vec:   vec,
	}
	s.vecMu.Unlock()
}

func (s *Service) vectorForRow(row database.Memory) []float32 {
	s.vecMu.RLock()
	cached, ok := s.vecCache[row.ID]
	s.vecMu.RUnlock()
	if ok && cached.dim == row.EmbeddingDim && cached.model == row.EmbeddingModel {
		return cached.vec
	}
	vec := decodeFloat32s(row.EmbeddingVec)
	if len(vec) > 0 {
		s.vecMu.Lock()
		s.vecCache[row.ID] = cachedVec{model: row.EmbeddingModel, dim: row.EmbeddingDim, vec: vec}
		s.vecMu.Unlock()
	}
	return vec
}

func (s *Service) resolveScope(scope string, projectID uint, workspacePath string) (string, uint, error) {
	if projectID == 0 && strings.TrimSpace(workspacePath) != "" && s.projects != nil {
		if pid, _, ok := s.projects.ResolveProjectByPath(workspacePath); ok {
			projectID = pid
		}
	}
	sc := strings.ToLower(strings.TrimSpace(scope))
	switch sc {
	case "", ScopeGlobal:
		if projectID > 0 && sc == "" {
			return ScopeProject, projectID, nil
		}
		return ScopeGlobal, 0, nil
	case ScopeProject:
		if projectID == 0 {
			return "", 0, fmt.Errorf("%w: projectId is required for project scope", ErrInvalidMemory)
		}
		return ScopeProject, projectID, nil
	default:
		return "", 0, fmt.Errorf("%w: invalid scope %q", ErrInvalidMemory, scope)
	}
}

func (s *Service) toDTO(row database.Memory) MemoryDTO {
	var tags []string
	if strings.TrimSpace(row.Tags) != "" {
		_ = json.Unmarshal([]byte(row.Tags), &tags)
	}
	if tags == nil {
		tags = []string{}
	}
	var projectName string
	if row.ProjectID > 0 && s.projects != nil {
		projectName = s.projects.ProjectName(row.ProjectID)
	}
	return MemoryDTO{
		ID:              row.ID,
		Scope:           row.Scope,
		ProjectID:       row.ProjectID,
		ProjectName:     projectName,
		Category:        row.Category,
		Title:           row.Title,
		Content:         row.Content,
		Tags:            tags,
		Importance:      row.Importance,
		Source:          row.Source,
		SourceSessionID: row.SourceSessionID,
		DedupKey:        row.DedupKey,
		HasEmbedding:    len(row.EmbeddingVec) > 0,
		EmbeddingModel:  row.EmbeddingModel,
		HitCount:        row.HitCount,
		LastUsedAt:      row.LastUsedAt,
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}
}

func embeddingDocument(title, tags, content string) string {
	return strings.TrimSpace(title + "\n" + tags + "\n" + content)
}

func sanitizeText(raw string) string {
	return strings.TrimSpace(agents.RedactSecrets(strings.TrimSpace(raw)))
}

func normalizeCategory(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case CategoryPreference:
		return CategoryPreference
	case CategoryDecision:
		return CategoryDecision
	case CategoryExperience:
		return CategoryExperience
	default:
		return CategoryFact
	}
}

func normalizeSource(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case SourceAgent:
		return SourceAgent
	case SourceAutoExtract:
		return SourceAutoExtract
	default:
		return SourceManual
	}
}

func normalizeTags(tags []string) []string {
	if len(tags) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}

func clampImportance(v int) int {
	if v <= 0 {
		return 3
	}
	if v < 1 {
		return 1
	}
	if v > 5 {
		return 5
	}
	return v
}

func deriveTitle(content string) string {
	line := strings.SplitN(strings.TrimSpace(content), "\n", 2)[0]
	runes := []rune(strings.TrimSpace(line))
	if len(runes) > 40 {
		return string(runes[:40]) + "..."
	}
	return string(runes)
}

type openAICompleter struct {
	client *http.Client
}

func (c *openAICompleter) Complete(ctx context.Context, baseURL, apiKey, modelID, systemPrompt, userPrompt string, maxTokens int) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return "", fmt.Errorf("memory: llm base url is empty")
	}
	payload := map[string]any{
		"model": modelID,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
		"temperature": 0.1,
		"max_tokens":  maxTokens,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("memory: llm upstream %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Choices) == 0 {
		return "", nil
	}
	return parsed.Choices[0].Message.Content, nil
}
