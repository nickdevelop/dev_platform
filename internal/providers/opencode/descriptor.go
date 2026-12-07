package opencode

import (
	"devplatform/internal/core/agents"
	"devplatform/internal/providers/acp"
)

// Descriptor is the opencode backend's static description: the facts the
// platform's settings, diagnostics and UI present for it.
var Descriptor = agents.BackendDescriptor{
	ID:              agents.BackendOpenCodeV2,
	Label:           "OpenCode",
	Icon:            iconSVG,
	ShortName:       "OC",
	Binary:          "opencode",
	DefaultEnabled:  true,
	Order:           1,
	Tested:          "2.4.3",
	Minimum:         "2.0.0",
	Maximum:         "3.0.0",
	SupportsMCP:     true,
	PermissionModes: []string{acp.PermissionModeConfirm, acp.PermissionModeAuto},
	Color:           "#10B981",
}
