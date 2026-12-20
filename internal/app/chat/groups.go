package chat

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

func normalizeGroupName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", ErrInvalidGroupName
	}
	if utf8.RuneCountInString(name) > MaxGroupNameRunes {
		return "", ErrInvalidGroupName
	}
	return name, nil
}

// ListGroups returns all chat conversation groups.
func (s *Service) ListGroups() ([]ChatGroup, error) {
	groups, err := s.repo.ListGroups()
	if err != nil {
		return nil, err
	}
	if s.promptReader != nil {
		for i := range groups {
			if groups[i].PromptID > 0 {
				if p, err := s.promptReader.Get(groups[i].PromptID); err == nil && strings.TrimSpace(p.Content) != "" {
					groups[i].SystemPrompt = p.Content
				}
			}
		}
	}
	return groups, nil
}

// CreateGroup creates a new chat conversation group / assistant.
func (s *Service) CreateGroup(input CreateGroupInput) (ChatGroup, error) {
	name, err := normalizeGroupName(input.Name)
	if err != nil {
		return ChatGroup{}, err
	}
	maxSteps := input.MaxToolSteps
	if maxSteps <= 0 {
		maxSteps = 5
	} else if maxSteps > 20 {
		maxSteps = 20
	}
	systemPrompt := input.SystemPrompt
	if input.PromptID > 0 && s.promptReader != nil {
		if p, err := s.promptReader.Get(input.PromptID); err == nil && strings.TrimSpace(p.Content) != "" {
			systemPrompt = p.Content
		}
	}
	group := ChatGroup{
		Name:                name,
		DefaultModelID:      input.DefaultModelID,
		PromptID:            input.PromptID,
		SystemPrompt:        systemPrompt,
		Icon:                input.Icon,
		ShowInFloat:         input.ShowInFloat,
		EnablePlatformTools: input.EnablePlatformTools,
		MaxToolSteps:        maxSteps,
		EnableMCP:           input.EnableMCP,
		EnabledMCPServers:   normalizeServerList(input.EnabledMCPServers),
	}
	if err := s.repo.CreateGroup(&group); err != nil {
		return ChatGroup{}, err
	}
	return group, nil
}

// UpdateGroup updates an existing chat conversation group / assistant.
func (s *Service) UpdateGroup(id uint, input UpdateGroupInput) (ChatGroup, error) {
	group, err := s.repo.GetGroup(id)
	if err != nil {
		return ChatGroup{}, err
	}
	name, err := normalizeGroupName(input.Name)
	if err != nil {
		return ChatGroup{}, err
	}
	maxSteps := input.MaxToolSteps
	if maxSteps <= 0 {
		maxSteps = 5
	} else if maxSteps > 20 {
		maxSteps = 20
	}
	group.Name = name
	group.DefaultModelID = input.DefaultModelID
	group.PromptID = input.PromptID
	if input.PromptID > 0 && s.promptReader != nil {
		if p, err := s.promptReader.Get(input.PromptID); err == nil && strings.TrimSpace(p.Content) != "" {
			group.SystemPrompt = p.Content
		}
	} else {
		group.SystemPrompt = input.SystemPrompt
	}
	group.Icon = input.Icon
	group.ShowInFloat = input.ShowInFloat
	group.EnablePlatformTools = input.EnablePlatformTools
	group.MaxToolSteps = maxSteps
	group.EnableMCP = input.EnableMCP
	group.EnabledMCPServers = normalizeServerList(input.EnabledMCPServers)
	if err := s.repo.UpdateGroup(&group); err != nil {
		return ChatGroup{}, err
	}
	return group, nil
}

func normalizeServerList(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, item := range in {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

// DeleteGroup removes a chat group / assistant and all chats inside it.
// Built-in system assistants (SystemKey != "") cannot be deleted.
func (s *Service) DeleteGroup(id uint) error {
	group, err := s.repo.GetGroup(id)
	if err != nil {
		return err
	}
	if group.SystemKey != "" {
		return ErrGroupLocked
	}
	chats, _, err := s.repo.ListChats(MaxListLimit, 0)
	if err == nil {
		for _, c := range chats {
			if c.GroupID == id {
				if run := s.manager.currentRun(c.ID); run != nil {
					run.cancel()
					waitCtx, cancel := context.WithTimeout(context.Background(), destroyWait)
					s.manager.wait(run, waitCtx)
					cancel()
				}
				s.manager.broadcast(c.ID, Event{
					ChatID:    c.ID,
					Timestamp: time.Now().UTC(),
					Type:      EventClosed,
					Reason:    "group_deleted",
				})
				s.manager.remove(c.ID)
			}
		}
	}
	return s.repo.DeleteGroup(id)
}

// EnsureBuiltinGroups idempotently ensures all platform-owned built-in
// assistants exist in the database.
func (s *Service) EnsureBuiltinGroups() error {
	_, err := s.EnsurePromptPolishGroup()
	return err
}

// EnsurePromptPolishGroup returns the platform-owned prompt-polish assistant,
// creating it with the default baseline system prompt if missing.
func (s *Service) EnsurePromptPolishGroup() (ChatGroup, error) {
	s.builtinMu.Lock()
	defer s.builtinMu.Unlock()

	if group, err := s.repo.GetGroupBySystemKey(SystemKeyPromptPolish); err == nil {
		if s.promptReader != nil && group.PromptID > 0 {
			if p, pErr := s.promptReader.Get(group.PromptID); pErr == nil && strings.TrimSpace(p.Content) != "" {
				group.SystemPrompt = p.Content
			}
		}
		return group, nil
	} else if !errors.Is(err, ErrGroupNotFound) {
		return ChatGroup{}, err
	}

	group := ChatGroup{
		Name:              PromptPolishGroupName,
		DefaultModelID:    0,
		SystemPrompt:      DefaultPromptPolishSystemPrompt,
		MaxToolSteps:      5,
		EnabledMCPServers: []string{},
		SystemKey:         SystemKeyPromptPolish,
	}
	if err := s.repo.CreateGroup(&group); err != nil {
		if existing, lookupErr := s.repo.GetGroupBySystemKey(SystemKeyPromptPolish); lookupErr == nil {
			return existing, nil
		}
		return ChatGroup{}, err
	}
	return group, nil
}

// ResetGroupPrompt restores a built-in assistant's system prompt to its
// platform default baseline and clears any referenced prompt template.
func (s *Service) ResetGroupPrompt(id uint) (ChatGroup, error) {
	group, err := s.repo.GetGroup(id)
	if err != nil {
		return ChatGroup{}, err
	}
	if group.SystemKey != SystemKeyPromptPolish {
		return ChatGroup{}, ErrGroupLocked
	}
	group.PromptID = 0
	group.SystemPrompt = DefaultPromptPolishSystemPrompt
	if err := s.repo.UpdateGroup(&group); err != nil {
		return ChatGroup{}, err
	}
	return group, nil
}

// GetPromptPolishModelID returns the model ID configured on the built-in
// prompt-polish assistant.
func (s *Service) GetPromptPolishModelID() (uint, error) {
	group, err := s.EnsurePromptPolishGroup()
	if err != nil {
		return 0, err
	}
	return group.DefaultModelID, nil
}

// SetPromptPolishModelID updates the model ID on the built-in prompt-polish
// assistant.
func (s *Service) SetPromptPolishModelID(modelID uint) error {
	group, err := s.EnsurePromptPolishGroup()
	if err != nil {
		return err
	}
	if group.DefaultModelID == modelID {
		return nil
	}
	group.DefaultModelID = modelID
	return s.repo.UpdateGroup(&group)
}
