package opencode

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"devplatform/internal/core/agents"
)

var _ agents.Diagnostician = (*Adapter)(nil)

const maxDiagnosticDetailLen = 512

// Diagnostics runs the opencode pre-flight checks: executable resolution and CLI
// version verification against Descriptor's tested range.
func (a *Adapter) Diagnostics(ctx context.Context) agents.BackendDiagnostics {
	supported := Descriptor.SupportedVersion()
	caps := a.Capabilities()
	report := agents.BackendDiagnostics{
		Backend:       agents.BackendOpenCodeV2,
		TestedVersion: supported.Tested,
		Checks:        []agents.Diagnostic{},
		Capabilities:  &caps,
	}

	resolved, err := a.probePath()
	if err != nil {
		report.Checks = append(report.Checks, agents.Diagnostic{
			Kind:    agents.DiagnosticExecutable,
			Status:  agents.DiagnosticError,
			Message: fmt.Sprintf("%s; install opencode or point the adapter at the binary", agents.RedactSecrets(err.Error())),
		})
		report.Status = agents.DiagnosticError
		return report
	}
	report.Checks = append(report.Checks, agents.Diagnostic{
		Kind:    agents.DiagnosticExecutable,
		Status:  agents.DiagnosticOK,
		Message: fmt.Sprintf("opencode executable %q found", resolved),
	})

	version, versionCheck := a.checkVersion(ctx, supported)
	report.Version = version
	report.Checks = append(report.Checks, versionCheck)
	report.Status = agents.AggregateStatus(report.Checks)
	return report
}

func (a *Adapter) checkVersion(ctx context.Context, supported agents.SupportedVersion) (string, agents.Diagnostic) {
	raw, err := a.runVersion(ctx)
	if err != nil {
		return "", agents.Diagnostic{
			Kind:    agents.DiagnosticVersion,
			Status:  agents.DiagnosticWarning,
			Message: fmt.Sprintf("could not determine the opencode CLI version (%s); the tested version is %s", agents.RedactSecrets(err.Error()), supported.Tested),
		}
	}
	parsed, ok := agents.ParseVersion(raw)
	if !ok {
		return "", agents.Diagnostic{
			Kind:    agents.DiagnosticVersion,
			Status:  agents.DiagnosticWarning,
			Message: fmt.Sprintf("opencode reported an unparseable version %q; the tested version is %s", truncateDiagnostic(agents.RedactSecrets(raw)), supported.Tested),
		}
	}
	versionStr := fmt.Sprintf("%d.%d.%d", parsed.Major, parsed.Minor, parsed.Patch)
	if !parsed.InRange(supported) {
		return versionStr, agents.Diagnostic{
			Kind:    agents.DiagnosticVersion,
			Status:  agents.DiagnosticWarning,
			Message: fmt.Sprintf("opencode CLI %s is outside the tested range [%s, %s); the tested version is %s", versionStr, supported.Minimum, supported.Maximum, supported.Tested),
			Detail:  truncateDiagnostic(agents.RedactSecrets(raw)),
		}
	}
	return versionStr, agents.Diagnostic{
		Kind:    agents.DiagnosticVersion,
		Status:  agents.DiagnosticOK,
		Message: fmt.Sprintf("opencode CLI %s is within the tested range [%s, %s)", versionStr, supported.Minimum, supported.Maximum),
		Detail:  truncateDiagnostic(agents.RedactSecrets(raw)),
	}
}

func (a *Adapter) runVersion(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	cmd, err := a.backendCommand(ctx, "--version")
	if err != nil {
		return "", err
	}
	out, err := cmd.Output()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
		return "", fmt.Errorf("%w: %s", err, truncateDiagnostic(string(exitErr.Stderr)))
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func truncateDiagnostic(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxDiagnosticDetailLen {
		return s
	}
	return s[:maxDiagnosticDetailLen] + "..."
}
