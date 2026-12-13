package settings

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const coderPluginsConfigKey = "platform:engines:coder:plugins"

var (
	ErrInvalidCoderPlugin  = errors.New("settings: invalid coder plugin")
	ErrCoderPluginNotFound = errors.New("settings: coder plugin not found")
)

// CoderPluginHookAction describes one lifecycle hook binding on a CoderPlugin.
// Mode "prompt" injects Prompt text at the hook point; "script" is reserved for
// future script execution support.
type CoderPluginHookAction struct {
	Mode       string   `json:"mode"`
	Prompt     string   `json:"prompt,omitempty"`
	ToolNames  []string `json:"toolNames,omitempty"`
	ScriptLang string   `json:"scriptLang,omitempty"`
	ScriptCode string   `json:"scriptCode,omitempty"`
}

// CoderPlugin is a configurable, toggleable hook plugin for the coder engine.
type CoderPlugin struct {
	ID                string                 `json:"id"`
	Name              string                 `json:"name"`
	Description       string                 `json:"description,omitempty"`
	Enabled           bool                   `json:"enabled"`
	BeforeUserMessage *CoderPluginHookAction `json:"beforeUserMessage,omitempty"`
	BeforeToolCall    *CoderPluginHookAction `json:"beforeToolCall,omitempty"`
	AfterToolCall     *CoderPluginHookAction `json:"afterToolCall,omitempty"`
	BeforeTurnEnd     *CoderPluginHookAction `json:"beforeTurnEnd,omitempty"`
	BeforeCompact     *CoderPluginHookAction `json:"beforeCompact,omitempty"`
	CreatedAt         string                 `json:"createdAt,omitempty"`
	UpdatedAt         string                 `json:"updatedAt,omitempty"`
}

func (s *Service) loadCoderPluginsLocked() ([]CoderPlugin, error) {
	raw, found, err := s.repo.Get(coderPluginsConfigKey)
	if err != nil {
		return nil, err
	}
	if !found || strings.TrimSpace(raw) == "" {
		return []CoderPlugin{}, nil
	}
	var plugins []CoderPlugin
	if err := json.Unmarshal([]byte(raw), &plugins); err != nil {
		return []CoderPlugin{}, nil
	}
	return plugins, nil
}

func (s *Service) saveCoderPluginsLocked(plugins []CoderPlugin) error {
	data, err := json.Marshal(plugins)
	if err != nil {
		return err
	}
	return s.repo.Set(coderPluginsConfigKey, string(data))
}

func normalizePluginAction(action *CoderPluginHookAction) *CoderPluginHookAction {
	if action == nil {
		return nil
	}
	mode := strings.TrimSpace(action.Mode)
	if mode == "" {
		mode = "prompt"
	}
	prompt := strings.TrimSpace(action.Prompt)
	scriptCode := strings.TrimSpace(action.ScriptCode)
	if mode == "prompt" && prompt == "" {
		return nil
	}
	if mode == "script" && scriptCode == "" {
		return nil
	}
	var cleanTools []string
	for _, t := range action.ToolNames {
		if trimmed := strings.TrimSpace(t); trimmed != "" {
			cleanTools = append(cleanTools, trimmed)
		}
	}
	return &CoderPluginHookAction{
		Mode:       mode,
		Prompt:     prompt,
		ToolNames:  cleanTools,
		ScriptLang: strings.TrimSpace(action.ScriptLang),
		ScriptCode: scriptCode,
	}
}

func sanitizeCoderPlugin(p CoderPlugin) (CoderPlugin, error) {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return CoderPlugin{}, fmt.Errorf("%w: name is required", ErrInvalidCoderPlugin)
	}
	p.Description = strings.TrimSpace(p.Description)
	p.BeforeUserMessage = normalizePluginAction(p.BeforeUserMessage)
	p.BeforeToolCall = normalizePluginAction(p.BeforeToolCall)
	p.AfterToolCall = normalizePluginAction(p.AfterToolCall)
	p.BeforeTurnEnd = normalizePluginAction(p.BeforeTurnEnd)
	p.BeforeCompact = normalizePluginAction(p.BeforeCompact)
	return p, nil
}

func newPluginID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return "plug-" + hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("plug-%d", time.Now().UnixNano())
}

// CoderPlugins returns all configured coder engine plugins.
func (s *Service) CoderPlugins() ([]CoderPlugin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadCoderPluginsLocked()
}

// EnabledCoderPlugins returns only currently enabled coder engine plugins.
func (s *Service) EnabledCoderPlugins() ([]CoderPlugin, error) {
	all, err := s.CoderPlugins()
	if err != nil {
		return nil, err
	}
	out := make([]CoderPlugin, 0, len(all))
	for _, p := range all {
		if p.Enabled {
			out = append(out, p)
		}
	}
	return out, nil
}

// CreateCoderPlugin validates, assigns an ID, and persists a new coder plugin.
func (s *Service) CreateCoderPlugin(input CoderPlugin) (CoderPlugin, error) {
	clean, err := sanitizeCoderPlugin(input)
	if err != nil {
		return CoderPlugin{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	clean.ID = newPluginID()
	clean.CreatedAt = now
	clean.UpdatedAt = now

	s.mu.Lock()
	defer s.mu.Unlock()
	plugins, err := s.loadCoderPluginsLocked()
	if err != nil {
		return CoderPlugin{}, err
	}
	plugins = append(plugins, clean)
	if err := s.saveCoderPluginsLocked(plugins); err != nil {
		return CoderPlugin{}, err
	}
	return clean, nil
}

// UpdateCoderPlugin updates an existing coder plugin by ID.
func (s *Service) UpdateCoderPlugin(id string, input CoderPlugin) (CoderPlugin, error) {
	clean, err := sanitizeCoderPlugin(input)
	if err != nil {
		return CoderPlugin{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	plugins, err := s.loadCoderPluginsLocked()
	if err != nil {
		return CoderPlugin{}, err
	}
	idx := -1
	for i, existing := range plugins {
		if existing.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return CoderPlugin{}, ErrCoderPluginNotFound
	}
	clean.ID = id
	clean.CreatedAt = plugins[idx].CreatedAt
	clean.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	plugins[idx] = clean
	if err := s.saveCoderPluginsLocked(plugins); err != nil {
		return CoderPlugin{}, err
	}
	return clean, nil
}

// DeleteCoderPlugin removes a coder plugin by ID.
func (s *Service) DeleteCoderPlugin(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	plugins, err := s.loadCoderPluginsLocked()
	if err != nil {
		return err
	}
	filtered := make([]CoderPlugin, 0, len(plugins))
	found := false
	for _, existing := range plugins {
		if existing.ID == id {
			found = true
			continue
		}
		filtered = append(filtered, existing)
	}
	if !found {
		return ErrCoderPluginNotFound
	}
	return s.saveCoderPluginsLocked(filtered)
}

func (s *Service) handleListCoderPlugins(c *gin.Context) {
	list, err := s.CoderPlugins()
	if err != nil {
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.JSON(http.StatusOK, gin.H{"plugins": list})
}

func (s *Service) handleCreateCoderPlugin(c *gin.Context) {
	var req CoderPlugin
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	created, err := s.CreateCoderPlugin(req)
	if err != nil {
		if errors.Is(err, ErrInvalidCoderPlugin) {
			respondError(c, http.StatusBadRequest, "invalid_plugin")
			return
		}
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.JSON(http.StatusCreated, created)
}

func (s *Service) handleUpdateCoderPlugin(c *gin.Context) {
	var req CoderPlugin
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	updated, err := s.UpdateCoderPlugin(c.Param("pluginId"), req)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidCoderPlugin):
			respondError(c, http.StatusBadRequest, "invalid_plugin")
		case errors.Is(err, ErrCoderPluginNotFound):
			respondError(c, http.StatusNotFound, "not_found")
		default:
			respondError(c, http.StatusInternalServerError, "server_error")
		}
		return
	}
	c.JSON(http.StatusOK, updated)
}

func (s *Service) handleDeleteCoderPlugin(c *gin.Context) {
	if err := s.DeleteCoderPlugin(c.Param("pluginId")); err != nil {
		if errors.Is(err, ErrCoderPluginNotFound) {
			respondError(c, http.StatusNotFound, "not_found")
			return
		}
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.Status(http.StatusNoContent)
}
