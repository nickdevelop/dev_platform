package sessions

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"devplatform/internal/core/agents"
	"devplatform/internal/core/skills"
)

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
	// The platform tier (<dataDir>/skills) is intentionally excluded from slash
	// command discovery: only the embedded agent reads that directory (through its
	// system prompt skill list), so advertising it as a slash entry would offer
	// commands that external agent backends can never resolve.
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

func skillCommandsFromPaths(paths skills.DiscoveryPaths) []agents.PlatformCommand {
	loadedSkills := skills.LoadSkills(paths)
	if len(loadedSkills) == 0 {
		return []agents.PlatformCommand{}
	}
	seen := make(map[string]bool, len(loadedSkills))
	cmds := make([]agents.PlatformCommand, 0, len(loadedSkills))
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
	return cmds
}

// ListProjectCommands returns available /<skill-name> slash entries for a project
// or worktree without requiring an active session.
func (s *Service) ListProjectCommands(ctx context.Context, projectID uint, worktreeID uint) ([]agents.PlatformCommand, error) {
	paths := s.discoveryPathsForProject(projectID, worktreeID)
	return skillCommandsFromPaths(paths), nil
}

// ListCommands returns slash commands for the session: backends implementing
// SessionCommandLister (e.g. ACP) return their native dynamic commands, while
// other backends return discovered /<skill-name> entries only.
func (s *Service) ListCommands(ctx context.Context, projectID uint, sessionID string) ([]agents.PlatformCommand, error) {
	row, err := s.store.GetByID(sessionID)
	if err != nil {
		return nil, err
	}
	if row.ProjectID != projectID {
		return nil, ErrSessionNotFound
	}

	backendID := agents.BackendID(row.Backend)
	if adapter, err := s.adapter(backendID); err == nil {
		if lister, ok := adapter.(agents.SessionCommandLister); ok {
			ref := agents.SessionRef{
				InstanceID: row.InstanceID,
				Backend:    backendID,
				SessionID:  row.NativeSessionID,
				Title:      row.Title,
			}
			return lister.ListSessionCommands(ctx, ref)
		}
	}

	paths := s.discoveryPathsForInstance(row.InstanceID, row.ProjectID, row.WorktreeID)
	return skillCommandsFromPaths(paths), nil
}
