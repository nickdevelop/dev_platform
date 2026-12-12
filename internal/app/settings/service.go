// Package settings owns platform-wide configuration that is shared by the
// single operator: the appearance preferences applied by the web UI and the
// platform-level agent configuration. Values live in the platform `settings`
// table as JSON blobs, so the schema is unchanged as the configuration grows.
package settings

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"

	"devplatform/internal/core/agents"
	"devplatform/internal/core/platform"
)

// appearanceKey is the settings-table key holding the appearance JSON.
const appearanceKey = "appearance.config"

// quickAssistantKey is the settings-table key holding the quick-assistant
// feature toggle. It is kept apart from the visual appearance config so a
// feature switch never rewrites theme preferences.
const quickAssistantKey = "quick-assistant.config"

// promptPolishKey is the settings-table key holding the global prompt-polish
// assistant selection.
const promptPolishKey = "prompt-polish.config"

// agentGeneralKey is the settings-table key holding the agent general settings JSON.
const agentGeneralKey = "agent.general.config"

// ErrInvalidAppearance reports an appearance value outside the allowed set.
var ErrInvalidAppearance = errors.New("settings: invalid appearance")

// Appearance is the platform's shared visual configuration. It is JSON-stable
// and mirrors the frontend's Appearance DTO. The type of face is not part of
// it: the UI bundles its own fonts (web/src/fonts) and always uses them.
type Appearance struct {
	Theme             string `json:"theme"`
	FontSize          int    `json:"fontSize"`
	PlantumlMode      string `json:"plantumlMode"`
	PlantumlServerURL string `json:"plantumlServerUrl"`
}

// DefaultAppearance is the configuration used before the operator saves one.
func DefaultAppearance() Appearance {
	return Appearance{
		Theme:             "light",
		FontSize:          14,
		PlantumlMode:      "local",
		PlantumlServerURL: "https://www.plantuml.com/plantuml",
	}
}

// QuickAssistant is the platform-wide gate for the floating quick-assistant
// surface. It defaults to off so a fresh install does not show an unexplained
// floating control.
type QuickAssistant struct {
	Enabled bool `json:"enabled"`
}

// DefaultQuickAssistant is the configuration used before the operator saves one.
func DefaultQuickAssistant() QuickAssistant {
	return QuickAssistant{Enabled: false}
}

// PromptPolish configures the built-in prompt-polish feature: whether it is
// enabled globally and which model ID the built-in prompt-polish assistant uses.
type PromptPolish struct {
	Enabled bool `json:"enabled"`
	ModelID uint `json:"modelId"`
}

// DefaultPromptPolish is the configuration used before the operator saves one.
func DefaultPromptPolish() PromptPolish {
	return PromptPolish{Enabled: false, ModelID: 0}
}

// PromptPolishModelAccessor links settings with the built-in prompt-polish
// assistant's DefaultModelID so both surfaces share one source of truth.
type PromptPolishModelAccessor interface {
	GetPromptPolishModelID() (uint, error)
	SetPromptPolishModelID(modelID uint) error
}

// Allowed values. The frontend's presets mirror these lists.
var (
	validThemes = map[string]bool{
		"light":     true,
		"warm":      true,
		"cool":      true,
		"ocean":     true,
		"midnight":  true,
		"emerald":   true,
		"sky":       true,
		"bamboo":    true,
		"turquoise": true,
		"firework":  true,
		"ink":       true,
		"iris":      true,
	}
	validPlantumlModes = map[string]bool{"local": true, "online": true}
	presetFontSizes    = map[int]bool{12: true, 14: true, 16: true}
)

// normalizeFontSize folds legacy continuous sizes (the old 12–20 range) onto
// the three presets. Ties go to the lower tier so an old 13 ("small") stays
// small and an old 15 ("medium") stays medium.
func normalizeFontSize(size int) int {
	switch {
	case size <= 13:
		return 12
	case size <= 15:
		return 14
	default:
		return 16
	}
}

// Validate reports whether the appearance value is one the platform accepts.
func (a *Appearance) Validate() error {
	if !validThemes[a.Theme] {
		return fmt.Errorf("%w: theme %q", ErrInvalidAppearance, a.Theme)
	}
	if !presetFontSizes[a.FontSize] {
		return fmt.Errorf("%w: font size %d", ErrInvalidAppearance, a.FontSize)
	}
	if a.PlantumlMode == "" {
		a.PlantumlMode = "local"
	}
	if !validPlantumlModes[a.PlantumlMode] {
		return fmt.Errorf("%w: plantuml mode %q", ErrInvalidAppearance, a.PlantumlMode)
	}
	if a.PlantumlServerURL == "" {
		a.PlantumlServerURL = "https://www.plantuml.com/plantuml"
	}
	return nil
}

// Service reads and writes platform settings over the platform database.
type Service struct {
	repo Repository
	mu   sync.Mutex
	// now is the clock used for detection timestamps; tests override it.
	now func() time.Time
	// catalog describes every backend the platform knows: its default
	// enablement, executable name and presentation order.
	catalog *agents.Catalog
	// platform carries the OS port layer; tests inject the fake.
	platform platform.Platform
	// dataDir is the platform data directory where authoritative files like AGENTS.md live.
	dataDir string
	// promptPolishModel optionally links ModelID to the built-in prompt-polish assistant.
	promptPolishModel PromptPolishModelAccessor
}

// SetPromptPolishModelAccessor attaches the built-in prompt-polish assistant
// model accessor after service construction.
func (s *Service) SetPromptPolishModelAccessor(accessor PromptPolishModelAccessor) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.promptPolishModel = accessor
}

// Option configures a Service.
type Option func(*Service)

// WithDataDir configures the platform data directory for settings.
func WithDataDir(dir string) Option {
	return func(s *Service) {
		s.dataDir = dir
	}
}

// WithPlatform configures the OS platform abstraction for settings (useful in tests).
func WithPlatform(p platform.Platform) Option {
	return func(s *Service) {
		if p != nil {
			s.platform = p
		}
	}
}

// NewService builds the settings service over the platform database and the
// backend catalog.
func NewService(db *gorm.DB, catalog *agents.Catalog, opts ...Option) *Service {
	return NewServiceWithRepository(NewGORMRepository(db), catalog, opts...)
}

// NewServiceWithRepository builds the settings service over a custom repository.
func NewServiceWithRepository(repo Repository, catalog *agents.Catalog, opts ...Option) *Service {
	s := &Service{repo: repo, now: func() time.Time { return time.Now().UTC() }, catalog: catalog, platform: platform.New()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Appearance returns the saved appearance, or the default when none is saved.
func (s *Service) Appearance() (Appearance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadAppearance()
}

func (s *Service) loadAppearance() (Appearance, error) {
	val, found, err := s.repo.Get(appearanceKey)
	if err != nil {
		return Appearance{}, err
	}
	if !found {
		return DefaultAppearance(), nil
	}

	appearance := DefaultAppearance()
	if err := jsonUnmarshal(val, &appearance); err != nil {
		return Appearance{}, fmt.Errorf("settings: decode appearance: %w", err)
	}
	// Legacy blobs may hold any size in the retired 12–20 range. Fold them onto
	// a preset on read; the next save persists the normalized value.
	appearance.FontSize = normalizeFontSize(appearance.FontSize)
	return appearance, nil
}

// SetAppearance validates and persists the appearance, returning the stored
// value. An invalid value is rejected without changing what is stored.
func (s *Service) SetAppearance(appearance Appearance) (Appearance, error) {
	if err := appearance.Validate(); err != nil {
		return Appearance{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := jsonMarshal(appearance)
	if err != nil {
		return Appearance{}, fmt.Errorf("settings: encode appearance: %w", err)
	}
	if err := s.repo.Set(appearanceKey, data); err != nil {
		return Appearance{}, err
	}
	return appearance, nil
}

// QuickAssistant returns the saved quick-assistant toggle, or the default
// (disabled) when none is saved.
func (s *Service) QuickAssistant() (QuickAssistant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadQuickAssistant()
}

func (s *Service) loadQuickAssistant() (QuickAssistant, error) {
	val, found, err := s.repo.Get(quickAssistantKey)
	if err != nil {
		return QuickAssistant{}, err
	}
	if !found {
		return DefaultQuickAssistant(), nil
	}
	config := DefaultQuickAssistant()
	if err := jsonUnmarshal(val, &config); err != nil {
		return QuickAssistant{}, fmt.Errorf("settings: decode quick assistant: %w", err)
	}
	return config, nil
}

// SetQuickAssistant persists the feature toggle and returns the stored value.
func (s *Service) SetQuickAssistant(config QuickAssistant) (QuickAssistant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := jsonMarshal(config)
	if err != nil {
		return QuickAssistant{}, fmt.Errorf("settings: encode quick assistant: %w", err)
	}
	if err := s.repo.Set(quickAssistantKey, data); err != nil {
		return QuickAssistant{}, err
	}
	return config, nil
}

// PromptPolish returns the saved prompt-polish configuration, or the default
// (disabled, ModelID 0) when none is saved.
func (s *Service) PromptPolish() (PromptPolish, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadPromptPolish()
}

func (s *Service) loadPromptPolish() (PromptPolish, error) {
	config := DefaultPromptPolish()
	val, found, err := s.repo.Get(promptPolishKey)
	if err != nil {
		return PromptPolish{}, err
	}
	if found {
		if err := jsonUnmarshal(val, &config); err != nil {
			return PromptPolish{}, fmt.Errorf("settings: decode prompt polish: %w", err)
		}
	}
	if s.promptPolishModel != nil {
		modelID, err := s.promptPolishModel.GetPromptPolishModelID()
		if err != nil {
			return PromptPolish{}, err
		}
		config.ModelID = modelID
	}
	return config, nil
}

// SetPromptPolish persists the prompt-polish configuration and returns the
// stored value.
func (s *Service) SetPromptPolish(config PromptPolish) (PromptPolish, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.promptPolishModel != nil {
		if err := s.promptPolishModel.SetPromptPolishModelID(config.ModelID); err != nil {
			return PromptPolish{}, err
		}
	}
	data, err := jsonMarshal(config)
	if err != nil {
		return PromptPolish{}, fmt.Errorf("settings: encode prompt polish: %w", err)
	}
	if err := s.repo.Set(promptPolishKey, data); err != nil {
		return PromptPolish{}, err
	}
	return config, nil
}
