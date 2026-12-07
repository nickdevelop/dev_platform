package opencode

import (
	"testing"

	"devplatform/internal/core/agents"
)

// TestDescriptorMatchesCompatibilityMatrix pins the opencode descriptor to the
// tested range documented in docs/agent-compatibility.md.
func TestDescriptorMatchesCompatibilityMatrix(t *testing.T) {
	d := Descriptor
	if d.ID != agents.BackendOpenCodeV2 || d.Binary != "opencode" || d.Label != "OpenCode" {
		t.Fatalf("identity = %+v", d)
	}
	if d.Color != "#10B981" {
		t.Fatalf("color = %q, want #10B981", d.Color)
	}
	if d.Tested != "2.4.3" || d.Minimum != "2.0.0" || d.Maximum != "3.0.0" {
		t.Fatalf("version range = %+v, want tested 2.4.3 in [2.0.0, 3.0.0)", d)
	}
	if !d.DefaultEnabled {
		t.Fatal("opencode must be enabled by default")
	}
	if !d.SupportsMCP {
		t.Fatal("opencode must advertise SupportsMCP")
	}
}

// TestDescriptorBoundsAreParseable proves every declared bound can classify a
// version; an unparseable bound would make the range match nothing.
func TestDescriptorBoundsAreParseable(t *testing.T) {
	for name, bound := range map[string]string{"tested": Descriptor.Tested, "minimum": Descriptor.Minimum, "maximum": Descriptor.Maximum} {
		if _, ok := agents.ParseVersion(bound); !ok {
			t.Fatalf("%s bound %q: not parseable", name, bound)
		}
	}
}
