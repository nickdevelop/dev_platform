package agents

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"sort"
)

// ErrCatalogEntry reports a descriptor the catalog refuses: an unknown backend
// id, a duplicate id, or a missing executable name.
var ErrCatalogEntry = errors.New("agents: invalid backend descriptor")

// SubagentRoleDescriptor describes a configurable subagent role exposed by
// an agent backend so operators can assign dedicated models per role without
// hard-coding role metadata in the generic settings or UI layers.
type SubagentRoleDescriptor struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// BackendDescriptor is the static, presentation-level description of one
// backend: what it is called, which executable it runs, whether it is on by
// default, and the version range it was tested against. Adapter packages export
// their own descriptor, so the platform's settings, diagnostics and UI read
// these facts from one place instead of keeping parallel tables.
type BackendDescriptor struct {
	// ID is the backend identifier the descriptor describes.
	ID BackendID
	// Label is the display name, such as "OpenCode" or "Pi Agent".
	Label string
	// ShortName is an optional short logo identifier (e.g. "OC", "PI", "DS")
	// for compact UI badges.
	ShortName string
	// Binary is the default executable name resolved from PATH.
	Binary string
	// ResolveExecutable resolves name to a runnable path on platforms where
	// plain PATH lookup is not enough (Windows npm shims). Nil means the
	// platform Executables port default.
	ResolveExecutable func(name string) (string, error)
	// DefaultEnabled is the platform-wide enablement before an operator saves
	// a choice.
	DefaultEnabled bool
	// Order is the presentation order; lower values come first.
	Order int
	// Tested is the version the adapter was verified against.
	Tested string
	// Minimum and Maximum bound the supported version range as [Minimum,
	// Maximum).
	Minimum, Maximum string
	// Modes lists the transport modes a backend with more than one offers
	// (for example pi's "cli" and "rpc"). Empty means the backend has a
	// single transport and no mode control is shown.
	Modes []string
	// DefaultIdleTimeoutMinutes is the default idle duration in minutes before
	// a shared host process is reclaimed. 0 means no idle timeout is configured by default.
	DefaultIdleTimeoutMinutes int
	// DefaultMaxTurnSteps is the default per-turn tool-step limit for backends
	// driving an in-process agent loop. 0 means the backend does not configure
	// or bound tool steps through the platform.
	DefaultMaxTurnSteps int
	// Embedded reports that the backend does not run an external executable:
	// it executes inside the platform process. Binary stays empty, PATH
	// resolution and version checks do not apply, and the settings UI hides
	// path and detection controls.
	Embedded bool
	// OwnsSessionData reports that the backend persists its session
	// transcripts in the platform database, so the settings UI exposes a
	// session data management panel for it (list and delete).
	OwnsSessionData bool
	// SupportsUsage reports whether the backend supports querying quota and
	// usage statistics (e.g. via an implementation of UsageReporter).
	SupportsUsage bool
	// SupportsMCP reports whether the backend supports external MCP servers
	// (either embedded directly by the platform or synchronized via MCPConfigSyncer).
	SupportsMCP bool
	// PermissionModes lists the tool permission modes a backend supports
	// when the operator can choose how tool calls are approved (for example
	// builtin's "confirm" and "auto"). Empty means the backend has no
	// permission mode control.
	PermissionModes []string
	// HistoryModes lists the history reading strategies a backend supports
	// when initializing or explicitly reloading persisted session history
	// (for example agy's "agy" local transcript vs "acp" protocol session/load).
	// Empty means the backend has a single history strategy.
	HistoryModes []string
	// SubagentRoles lists the internal subagent roles whose models can be
	// overridden independently per backend. Empty means no subagent model
	// overrides are exposed.
	SubagentRoles []SubagentRoleDescriptor
	// Tone is an optional visual tone preference for backend tags in the UI
	// (such as "info", "warning", "primary", or "neutral"). It is the fallback
	// when Color is empty.
	Tone string
	// Color is an optional exact brand colour (#RRGGBB) for backend tags. It
	// takes precedence over Tone, so a backend can keep a precise identity
	// colour without the UI hard-coding backend ids.
	Color string
	// Icon is the optional SVG logo served to the workbench in place of the
	// short name. Nil means the backend has no logo and the UI falls back to
	// ShortName. The bytes are embedded by the adapter package.
	Icon []byte
}

// brandColorPattern is the only colour syntax a descriptor may declare. Keeping
// the value a plain hex literal means the UI can render it without parsing CSS
// and the catalog rejects anything that could smuggle in other properties.
var brandColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Catalog is the immutable set of backend descriptors the platform knows. It
// is built once at the composition root and shared read-only.
type Catalog struct {
	byID    map[BackendID]BackendDescriptor
	ordered []BackendDescriptor
}

// NewCatalog validates the descriptors and returns the catalog. It refuses an
// invalid backend id, a duplicate id, and a descriptor without an executable
// name, so a wiring mistake fails at startup.
func NewCatalog(descriptors ...BackendDescriptor) (*Catalog, error) {
	c := &Catalog{byID: make(map[BackendID]BackendDescriptor, len(descriptors))}
	for _, d := range descriptors {
		if !d.ID.Valid() {
			return nil, fmt.Errorf("%w: unknown backend %q", ErrCatalogEntry, d.ID)
		}
		if d.Binary == "" && !d.Embedded {
			return nil, fmt.Errorf("%w: backend %q has no executable name", ErrCatalogEntry, d.ID)
		}
		if d.Color != "" && !brandColorPattern.MatchString(d.Color) {
			return nil, fmt.Errorf("%w: backend %q has invalid colour %q", ErrCatalogEntry, d.ID, d.Color)
		}
		if len(d.Icon) > 0 && !bytes.Contains(d.Icon, []byte("<svg")) {
			return nil, fmt.Errorf("%w: backend %q icon is not an SVG document", ErrCatalogEntry, d.ID)
		}
		if _, exists := c.byID[d.ID]; exists {
			return nil, fmt.Errorf("%w: duplicate backend %q", ErrCatalogEntry, d.ID)
		}
		c.byID[d.ID] = d
		c.ordered = append(c.ordered, d)
	}
	sort.SliceStable(c.ordered, func(i, j int) bool { return c.ordered[i].Order < c.ordered[j].Order })
	return c, nil
}

// Get returns the descriptor for id, and whether the catalog knows it.
func (c *Catalog) Get(id BackendID) (BackendDescriptor, bool) {
	if c == nil {
		return BackendDescriptor{}, false
	}
	d, ok := c.byID[id]
	return d, ok
}

// All returns every descriptor in presentation order.
func (c *Catalog) All() []BackendDescriptor {
	if c == nil {
		return nil
	}
	out := make([]BackendDescriptor, len(c.ordered))
	copy(out, c.ordered)
	return out
}

// SupportedVersion returns the version range the descriptor declares, in the
// shape the diagnostics checks classify against.
func (d BackendDescriptor) SupportedVersion() SupportedVersion {
	return SupportedVersion{Tested: d.Tested, Minimum: d.Minimum, Maximum: d.Maximum}
}
