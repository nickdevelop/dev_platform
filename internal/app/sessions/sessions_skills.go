package sessions

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"devplatform/internal/core/agents"
	"devplatform/internal/core/skills"
)

// PlatformCommands defines all slash commands designed and supported by the platform.
// Commands are categorized into action (functional) and prompt (prompt injection) commands.
// Currently, only the functional "compact" command is implemented.
var PlatformCommands = []agents.PlatformCommand{
	{
		Name:         "compact",
		Description:  "压缩当前会话上下文历史，减少 Token 占用",
		Category:     agents.CommandCategoryAction,
		ArgumentHint: "[可选说明]",
	},
}

// discoveryPathsForProject constructs search paths for a project/worktree without an active instance.
func (s *Service) discoveryPathsForProject(projectID uint, worktreeID uint) skills.DiscoveryPaths {
	paths := skills.DiscoveryPaths{}
	if s.projects != nil && projectID > 0 {
		var dir string
		var err error
		if worktreeID == 0 {
			dir, err = s.projects.ResolveDirectory(projectID)
		} else {
			dir, err = s.projects.ResolveWorktreeDirectory(projectID, worktreeID)
		}
		if err == nil && dir != "" {
			paths.ProjectSkillsDir = filepath.Join(dir, ".skills")
		}
	}
	userHomeFn := s.userHomeFn
	if userHomeFn == nil {
		userHomeFn = os.UserHomeDir
	}
	if home, err := userHomeFn(); err == nil && home != "" {
		paths.UserSkillsDir = filepath.Join(home, ".agents", "skills")
	}
	if s.dataDir != "" {
		paths.DataSkillsDir = filepath.Join(s.dataDir, "skills")
	}
	return paths
}

// discoveryPathsForInstance constructs search paths prioritizing the instance's directory,
// falling back to project/worktree resolution if the instance directory is unavailable.
func (s *Service) discoveryPathsForInstance(instanceID string, projectID uint, worktreeID uint) skills.DiscoveryPaths {
	paths := s.discoveryPathsForProject(projectID, worktreeID)
	if instanceID != "" && s.instances != nil {
		if inst, err := s.instances.Get(instanceID); err == nil && inst.Directory != "" {
			paths.ProjectSkillsDir = filepath.Join(inst.Directory, ".skills")
		}
	}
	return paths
}

// resolveMessagePrompt expands a slash command invoking an available skill into
// a structured skill invocation prompt before dispatching to an agent backend.
func (s *Service) resolveMessagePrompt(projectID uint, worktreeID uint, instanceID string, text string) string {
	if !strings.HasPrefix(strings.TrimSpace(text), "/") {
		return text
	}
	trimmed := strings.TrimSpace(text)
	parts := strings.SplitN(trimmed[1:], " ", 2)
	cmdName := strings.ToLower(strings.TrimSpace(parts[0]))
	var args string
	if len(parts) > 1 {
		args = strings.TrimSpace(parts[1])
	}
	paths := s.discoveryPathsForInstance(instanceID, projectID, worktreeID)
	matchedSkill, err := skills.ResolveSkill(paths, cmdName)
	if err != nil || matchedSkill == nil {
		return text
	}
	instructions, _ := skills.ReadSkillInstructions(matchedSkill.FilePath)
	return skills.BuildSkillInvocationPrompt(matchedSkill, instructions, args)
}

// ListProjectCommands returns platform commands and skills available for a project/worktree
// without requiring an active session (e.g. for new session composer autocomplete).
func (s *Service) ListProjectCommands(ctx context.Context, projectID uint, worktreeID uint) ([]agents.PlatformCommand, error) {
	cmds := make([]agents.PlatformCommand, 0, len(PlatformCommands)+8)
	cmds = append(cmds, PlatformCommands...)

	seen := make(map[string]bool, len(cmds))
	for _, cmd := range cmds {
		seen[strings.ToLower(cmd.Name)] = true
	}

	paths := s.discoveryPathsForProject(projectID, worktreeID)
	loadedSkills := skills.LoadSkills(paths)
	for _, sk := range loadedSkills {
		lowerName := strings.ToLower(sk.Name)
		if seen[lowerName] {
			continue
		}
		seen[lowerName] = true
		cmds = append(cmds, agents.PlatformCommand{
			Name:         sk.Name,
			Description:  sk.Description,
			Category:     agents.CommandCategoryPrompt,
			ArgumentHint: "[任务说明]",
		})
	}

	return cmds, nil
}

// ListCommands returns the platform-designed commands available for the session.
// Commands are owned and defined by the platform; they are not synchronized from downstream agents.
func (s *Service) ListCommands(ctx context.Context, projectID uint, sessionID string) ([]agents.PlatformCommand, error) {
	row, err := s.store.GetByID(sessionID)
	if err != nil {
		return nil, err
	}
	if row.ProjectID != projectID {
		return nil, ErrSessionNotFound
	}

	cmds := make([]agents.PlatformCommand, 0, len(PlatformCommands)+8)
	cmds = append(cmds, PlatformCommands...)

	seen := make(map[string]bool, len(cmds))
	for _, cmd := range cmds {
		seen[strings.ToLower(cmd.Name)] = true
	}

	paths := s.discoveryPathsForInstance(row.InstanceID, row.ProjectID, row.WorktreeID)
	loadedSkills := skills.LoadSkills(paths)
	for _, sk := range loadedSkills {
		lowerName := strings.ToLower(sk.Name)
		if seen[lowerName] {
			continue
		}
		seen[lowerName] = true
		cmds = append(cmds, agents.PlatformCommand{
			Name:         sk.Name,
			Description:  sk.Description,
			Category:     agents.CommandCategoryPrompt,
			ArgumentHint: "[任务说明]",
		})
	}

	return cmds, nil
}

// ExecuteCommand dispatches a platform-designed command for the session.
// For functional action commands like "compact", it delegates to the backend's SessionCompactor.
func (s *Service) ExecuteCommand(ctx context.Context, projectID uint, sessionID string, invocation agents.CommandInvocation) (*agents.CommandExecutionResult, error) {
	row, err := s.store.GetByID(sessionID)
	if err != nil {
		return nil, err
	}
	if row.ProjectID != projectID {
		return nil, ErrSessionNotFound
	}

	switch strings.ToLower(invocation.Name) {
	case "compact":
		if err := s.CompactSession(ctx, projectID, sessionID, invocation.Arguments); err != nil {
			return &agents.CommandExecutionResult{
				Handled: false,
				Error:   err.Error(),
			}, err
		}
		return &agents.CommandExecutionResult{
			Handled: true,
			Output:  "会话上下文已成功压缩。",
		}, nil
	default:
		return nil, fmt.Errorf("%w: unknown or unsupported command %q", ErrUnsupportedCapability, invocation.Name)
	}
}

// CompactSession requests manual context compaction on the session's agent backend.
func (s *Service) CompactSession(ctx context.Context, projectID uint, sessionID string, instructions string) error {
	row, err := s.store.GetByID(sessionID)
	if err != nil {
		return err
	}
	if row.ProjectID != projectID {
		return ErrSessionNotFound
	}

	backendID := agents.BackendID(row.Backend)
	adapter, err := s.adapter(backendID)
	if err != nil {
		return err
	}

	compactor, ok := adapter.(agents.SessionCompactor)
	if !ok {
		return fmt.Errorf("%w: session compaction", ErrUnsupportedCapability)
	}

	ref := agents.SessionRef{
		InstanceID: row.InstanceID,
		Backend:    backendID,
		SessionID:  row.NativeSessionID,
		Title:      row.Title,
	}

	return compactor.CompactSession(ctx, ref, instructions)
}

// OpenDebugLog opens the session's debug interaction log for reading.
func (s *Service) OpenDebugLog(ctx context.Context, projectID uint, sessionID string) (io.ReadCloser, int64, error) {
	row, err := s.loadScoped(projectID, sessionID)
	if err != nil {
		return nil, 0, err
	}
	adapter, err := s.adapter(agents.BackendID(row.Backend))
	if err != nil {
		return nil, 0, err
	}
	exporter, ok := adapter.(agents.DebugLogExporter)
	if !ok {
		return nil, 0, fmt.Errorf("%w: debug export", ErrUnsupportedCapability)
	}
	ref := agents.SessionRef{
		InstanceID: row.InstanceID,
		Backend:    agents.BackendID(row.Backend),
		SessionID:  row.NativeSessionID,
		Title:      row.Title,
	}
	return exporter.OpenDebugLog(ctx, ref)
}
