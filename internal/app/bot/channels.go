package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"devplatform/internal/app/chat"
	"devplatform/internal/app/database"
	"devplatform/internal/app/secrets"
	"devplatform/internal/core/agents"
	"devplatform/internal/core/channels"
)

// Descriptors returns all registered channel adapters.
func (s *Service) Descriptors() []channels.ChannelDescriptor {
	if s.registry == nil {
		return nil
	}
	return s.registry.Descriptors()
}

// ListChannels returns all configured channels.
func (s *Service) ListChannels() ([]Channel, error) {
	rows, err := s.repo.ListChannels()
	if err != nil {
		return nil, err
	}
	out := make([]Channel, 0, len(rows))
	for _, row := range rows {
		out = append(out, s.toDTO(row))
	}
	return out, nil
}

// GetChannel returns one channel by ID.
func (s *Service) GetChannel(id uint) (Channel, error) {
	row, err := s.repo.GetChannel(id)
	if err != nil {
		return Channel{}, err
	}
	return s.toDTO(row), nil
}

// CreateChannel creates a new message channel bound to either an AI Assistant or Project+Role+Embedded Agent.
// Conversations and sessions are lazily created when inbound dialogue begins (single-channel mode).
func (s *Service) CreateChannel(ctx context.Context, input CreateChannelInput) (Channel, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return Channel{}, fmt.Errorf("%w: name is required", ErrInvalidChannel)
	}
	chType := strings.TrimSpace(input.ChannelType)
	if chType == "" {
		return Channel{}, fmt.Errorf("%w: channelType is required", ErrInvalidChannel)
	}
	if s.registry != nil {
		if _, err := s.registry.Get(channels.ChannelType(chType)); err != nil {
			return Channel{}, ErrUnknownChannelType
		}
	}

	mode, err := normalizeTargetMode(input.TargetMode)
	if err != nil {
		return Channel{}, err
	}

	typingIndicator := true
	if input.TypingIndicator != nil {
		typingIndicator = *input.TypingIndicator
	}
	autoNotify := true
	if input.AutoNotify != nil {
		autoNotify = *input.AutoNotify
	}
	maxReplyLength := defaultMaxReplyLength
	if input.MaxReplyLength != nil && *input.MaxReplyLength > 0 {
		maxReplyLength = *input.MaxReplyLength
	}
	enableMCP := false
	if input.EnableMCP != nil {
		enableMCP = *input.EnableMCP
	}
	mcpJSON := encodeServerList(input.EnabledMCPServers)

	row := database.BotChannel{
		Name:              name,
		ChannelType:       chType,
		Enabled:           false,
		Status:            StatusUnconfigured,
		TargetMode:        mode,
		ModelID:           input.ModelID,
		PromptID:          input.PromptID,
		SystemPrompt:      strings.TrimSpace(input.SystemPrompt),
		DefaultProjectID:  input.DefaultProjectID,
		WorktreeID:        input.WorktreeID,
		DefaultBackend:    string(s.defaultAgentBackend),
		AgentModel:        strings.TrimSpace(input.AgentModel),
		ChatGroupID:       input.ChatGroupID,
		TypingIndicator:   typingIndicator,
		AutoNotify:        autoNotify,
		MaxReplyLength:    maxReplyLength,
		EnableMCP:         enableMCP,
		EnabledMCPServers: mcpJSON,
	}

	if err := s.validateChannelBinding(&row); err != nil {
		return Channel{}, err
	}

	if err := s.repo.CreateChannel(&row); err != nil {
		return Channel{}, err
	}
	dto := s.toDTO(row)
	s.broadcastChannelStatus(dto)
	return dto, nil
}

// UpdateChannel updates mutable configuration fields of a channel.
func (s *Service) UpdateChannel(ctx context.Context, id uint, input UpdateChannelInput) (Channel, error) {
	row, err := s.repo.GetChannel(id)
	if err != nil {
		return Channel{}, err
	}
	if row.TargetMode == "" {
		row.TargetMode = TargetModeAssistant
	}

	var chatUpdate chat.UpdateInput
	needChatSync := false
	prevMode := row.TargetMode
	prevGroupID := row.ChatGroupID
	prevProjectID := row.DefaultProjectID
	prevWorktreeID := row.WorktreeID

	if input.Name != nil {
		trimmed := strings.TrimSpace(*input.Name)
		if trimmed == "" {
			return Channel{}, fmt.Errorf("%w: name cannot be empty", ErrInvalidChannel)
		}
		if row.Name != trimmed {
			row.Name = trimmed
			title := fmt.Sprintf("Bot · %s", trimmed)
			chatUpdate.Title = &title
			needChatSync = true
		}
	}
	if input.TargetMode != nil {
		mode, mErr := normalizeTargetMode(*input.TargetMode)
		if mErr != nil {
			return Channel{}, mErr
		}
		row.TargetMode = mode
	}
	if input.ChatGroupID != nil {
		row.ChatGroupID = *input.ChatGroupID
	}
	if input.ModelID != nil && row.ModelID != *input.ModelID {
		row.ModelID = *input.ModelID
		if *input.ModelID > 0 {
			mID := *input.ModelID
			chatUpdate.ModelID = &mID
			needChatSync = true
		}
	}
	if input.DefaultProjectID != nil {
		row.DefaultProjectID = *input.DefaultProjectID
	}
	if input.WorktreeID != nil {
		row.WorktreeID = *input.WorktreeID
	}
	if input.PromptID != nil {
		row.PromptID = *input.PromptID
	}
	if input.SystemPrompt != nil {
		row.SystemPrompt = strings.TrimSpace(*input.SystemPrompt)
	}
	if input.AgentModel != nil {
		row.AgentModel = strings.TrimSpace(*input.AgentModel)
	}
	if input.TypingIndicator != nil {
		row.TypingIndicator = *input.TypingIndicator
	}
	if input.AutoNotify != nil {
		row.AutoNotify = *input.AutoNotify
	}
	if input.MaxReplyLength != nil && *input.MaxReplyLength > 0 {
		row.MaxReplyLength = *input.MaxReplyLength
	}
	if input.EnableMCP != nil {
		row.EnableMCP = *input.EnableMCP
	}
	if input.EnabledMCPServers != nil {
		row.EnabledMCPServers = encodeServerList(input.EnabledMCPServers)
	}
	if row.TargetMode == TargetModeAgent && row.DefaultBackend == "" {
		row.DefaultBackend = string(s.defaultAgentBackend)
	}

	if err := s.validateChannelBinding(&row); err != nil {
		return Channel{}, err
	}

	// Reset stale active binding when target service coordinates change so the next
	// message creates a context matching the updated binding.
	if row.TargetMode != prevMode || (row.TargetMode == TargetModeAssistant && row.ChatGroupID != prevGroupID) {
		row.ChatID = 0
		needChatSync = false
	}
	if row.TargetMode != prevMode || (row.TargetMode == TargetModeAgent && (row.DefaultProjectID != prevProjectID || row.WorktreeID != prevWorktreeID)) {
		row.ActiveSessionID = ""
	}

	if err := s.repo.UpdateChannel(&row); err != nil {
		return Channel{}, err
	}
	if needChatSync && row.ChatID > 0 && s.chats != nil {
		_, _ = s.chats.Update(row.ChatID, chatUpdate)
	}
	if input.Enabled != nil {
		if *input.Enabled && !row.Enabled {
			if err := s.StartChannel(id); err != nil {
				return Channel{}, err
			}
			return s.GetChannel(id)
		}
		if !*input.Enabled && row.Enabled {
			if err := s.StopChannel(id); err != nil {
				return Channel{}, err
			}
			return s.GetChannel(id)
		}
	}
	dto := s.toDTO(row)
	s.broadcastChannelStatus(dto)
	return dto, nil
}

// ResetChannelContext explicitly creates a fresh bot chat or agent session and binds
// it to the channel as the active single-channel context.
func (s *Service) ResetChannelContext(ctx context.Context, id uint) (Channel, error) {
	row, err := s.repo.GetChannel(id)
	if err != nil {
		return Channel{}, err
	}
	if row.TargetMode == "" {
		row.TargetMode = TargetModeAssistant
	}

	switch row.TargetMode {
	case TargetModeAgent:
		if _, err := s.createAndBindAgentSession(ctx, &row, ""); err != nil {
			return Channel{}, err
		}
	default:
		if _, err := s.createAndBindAssistantChat(&row); err != nil {
			return Channel{}, err
		}
	}
	dto := s.toDTO(row)
	s.broadcastChannelStatus(dto)
	return dto, nil
}

// DeleteChannel stops the channel runtime, removes stored secrets and active chat pointer,
// and deletes the channel row.
func (s *Service) DeleteChannel(ctx context.Context, id uint) error {
	row, err := s.repo.GetChannel(id)
	if err != nil {
		return err
	}
	_ = s.CancelQRLogin(id)
	_ = s.StopChannel(id)
	if row.SecretRef != "" && s.secrets != nil {
		_ = s.secrets.Delete(ctx, row.SecretRef)
	}
	if row.ChatID > 0 && s.chats != nil {
		_ = s.chats.Delete(row.ChatID)
	}
	if err := s.repo.DeleteChannel(id); err != nil {
		return err
	}
	s.broadcastEvent(strconv.FormatUint(uint64(id), 10), "status_change", map[string]any{
		"channelId": id,
		"deleted":   true,
	})
	return nil
}

// StartQRLogin starts a QR code login flow for a channel and broadcasts live progress.
func (s *Service) StartQRLogin(ctx context.Context, id uint) (QRLoginState, error) {
	row, err := s.repo.GetChannel(id)
	if err != nil {
		return QRLoginState{}, err
	}
	adapter, err := s.registry.Get(channels.ChannelType(row.ChannelType))
	if err != nil {
		return QRLoginState{}, err
	}
	if !adapter.Descriptor().SupportsQRLogin {
		return QRLoginState{}, ErrUnsupportedLogin
	}

	_ = s.CancelQRLogin(id)
	_ = s.StopChannel(id)

	loginSess, err := adapter.StartLogin(ctx)
	if err != nil {
		_ = s.repo.UpdateChannelState(id, StatusError, err.Error(), nil)
		return QRLoginState{}, err
	}

	waitCtx, cancel := context.WithTimeout(s.baseCtx, qrLoginTimeout)
	initial := QRLoginState{
		ChannelID: id,
		Status:    string(channels.LoginPending),
		QRCode:    loginSess.QRCode,
		QRURL:     loginSess.QRURL,
	}

	s.mu.Lock()
	s.qrLogins[id] = cancel
	s.qrStates[id] = initial
	s.mu.Unlock()

	_ = s.repo.UpdateChannelState(id, StatusWaitingQR, "", nil)
	s.broadcastQRState(initial)
	if updated, gErr := s.GetChannel(id); gErr == nil {
		s.broadcastChannelStatus(updated)
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			cancel()
			s.mu.Lock()
			delete(s.qrLogins, id)
			s.mu.Unlock()
		}()

		creds, waitErr := loginSess.Wait(waitCtx, func(ev channels.LoginEvent) {
			state := QRLoginState{
				ChannelID: id,
				Status:    string(ev.Status),
				QRCode:    ev.QRCode,
				QRURL:     ev.QRURL,
				Error:     ev.Error,
			}
			s.mu.Lock()
			s.qrStates[id] = state
			s.mu.Unlock()
			s.broadcastQRState(state)

			if ev.Status == channels.LoginScanned {
				_ = s.repo.UpdateChannelState(id, StatusScanned, "", nil)
				if ch, err := s.GetChannel(id); err == nil {
					s.broadcastChannelStatus(ch)
				}
			}
		})

		if waitErr != nil {
			nextStatus := StatusError
			if errors.Is(waitErr, channels.ErrQRCodeExpired) || errors.Is(waitErr, channels.ErrLoginTimeout) {
				nextStatus = StatusExpired
			} else if errors.Is(waitErr, channels.ErrQRCodeCancelled) || errors.Is(waitErr, context.Canceled) {
				nextStatus = StatusUnconfigured
			}
			state := QRLoginState{
				ChannelID: id,
				Status:    nextStatus,
				Error:     waitErr.Error(),
			}
			s.mu.Lock()
			s.qrStates[id] = state
			s.mu.Unlock()
			_ = s.repo.UpdateChannelState(id, nextStatus, waitErr.Error(), nil)
			s.broadcastQRState(state)
			if ch, err := s.GetChannel(id); err == nil {
				s.broadcastChannelStatus(ch)
			}
			return
		}

		if creds != nil {
			if err := s.saveCredentialsAndStart(id, *creds); err != nil {
				state := QRLoginState{
					ChannelID: id,
					Status:    string(channels.LoginError),
					Error:     err.Error(),
				}
				s.mu.Lock()
				s.qrStates[id] = state
				s.mu.Unlock()
				_ = s.repo.UpdateChannelState(id, StatusError, err.Error(), nil)
				s.broadcastQRState(state)
				return
			}
			state := QRLoginState{
				ChannelID: id,
				Status:    string(channels.LoginConfirmed),
			}
			s.mu.Lock()
			s.qrStates[id] = state
			s.mu.Unlock()
			s.broadcastQRState(state)
		}
	}()

	return initial, nil
}

// CancelQRLogin aborts any active QR login session for the channel.
func (s *Service) CancelQRLogin(id uint) error {
	s.mu.Lock()
	cancel, ok := s.qrLogins[id]
	if ok {
		delete(s.qrLogins, id)
	}
	delete(s.qrStates, id)
	s.mu.Unlock()
	if ok && cancel != nil {
		cancel()
	}
	return nil
}

// QRLoginStatus returns the latest known QR login state for a channel.
func (s *Service) QRLoginStatus(id uint) (QRLoginState, error) {
	if _, err := s.repo.GetChannel(id); err != nil {
		return QRLoginState{}, err
	}
	s.mu.Lock()
	state, ok := s.qrStates[id]
	s.mu.Unlock()
	if !ok {
		return QRLoginState{ChannelID: id, Status: StatusUnconfigured}, nil
	}
	return state, nil
}

func (s *Service) saveCredentialsAndStart(id uint, creds channels.Credentials) error {
	row, err := s.repo.GetChannel(id)
	if err != nil {
		return err
	}
	ref := row.SecretRef
	if ref == "" {
		newRef, err := secrets.NewSecretID()
		if err != nil {
			return err
		}
		ref = newRef
	}
	raw, err := json.Marshal(creds)
	if err != nil {
		return err
	}
	if err := s.secrets.Set(s.baseCtx, ref, string(raw)); err != nil {
		return err
	}
	row.SecretRef = ref
	if creds.AccountID != "" {
		row.AccountID = creds.AccountID
	} else if creds.UserID != "" {
		row.AccountID = creds.UserID
	}
	row.Enabled = true
	row.LastError = ""
	if err := s.repo.UpdateChannel(&row); err != nil {
		return err
	}
	return s.StartChannel(id)
}

// StartChannel starts the long-polling listener and inbound worker for channel id.
func (s *Service) StartChannel(id uint) error {
	row, err := s.repo.GetChannel(id)
	if err != nil {
		return err
	}
	if row.SecretRef == "" {
		return ErrMissingCredentials
	}
	creds, err := s.loadCredentials(row.SecretRef)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrMissingCredentials, err)
	}
	adapter, err := s.registry.Get(channels.ChannelType(row.ChannelType))
	if err != nil {
		return err
	}

	_ = s.StopChannel(id)

	row.Enabled = true
	row.LastError = ""
	_ = s.repo.UpdateChannel(&row)

	rtCtx, cancel := context.WithCancel(s.baseCtx)
	rt := &channelRuntime{
		cancel: cancel,
		queue:  make(chan inboundWork, 64),
	}

	s.mu.Lock()
	s.runtimes[id] = rt
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runChannelWorker(rtCtx, id, rt.queue)
	}()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			cancel()
			s.mu.Lock()
			if cur, ok := s.runtimes[id]; ok && cur == rt {
				delete(s.runtimes, id)
			}
			s.mu.Unlock()
		}()

		err := adapter.Listen(rtCtx, creds, row.UpdateCursor, channels.ListenCallbacks{
			OnReady: func() {
				now := time.Now().UTC()
				_ = s.repo.UpdateChannelState(id, StatusConnected, "", &now)
				if dto, gErr := s.GetChannel(id); gErr == nil {
					s.broadcastChannelStatus(dto)
				}
			},
			OnCursor: func(cursor string) {
				_ = s.repo.UpdateChannelCursor(id, cursor)
			},
			OnMessage: func(msgCtx context.Context, msg channels.InboundMessage) error {
				select {
				case rt.queue <- inboundWork{msg: msg}:
					return nil
				case <-msgCtx.Done():
					return msgCtx.Err()
				}
			},
		})

		if rtCtx.Err() != nil {
			return
		}

		if errors.Is(err, channels.ErrSessionExpired) {
			if row.SecretRef != "" && s.secrets != nil {
				_ = s.secrets.Delete(s.baseCtx, row.SecretRef)
			}
			if latest, gErr := s.repo.GetChannel(id); gErr == nil {
				latest.SecretRef = ""
				latest.Enabled = false
				latest.Status = StatusExpired
				latest.LastError = err.Error()
				_ = s.repo.UpdateChannel(&latest)
				s.broadcastChannelStatus(s.toDTO(latest))
			}
			return
		}

		errText := ""
		if err != nil {
			errText = err.Error()
		}
		_ = s.repo.UpdateChannelState(id, StatusError, errText, nil)
		if dto, gErr := s.GetChannel(id); gErr == nil {
			s.broadcastChannelStatus(dto)
		}
	}()

	return nil
}

// StopChannel stops a running channel listener cleanly.
func (s *Service) StopChannel(id uint) error {
	row, err := s.repo.GetChannel(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	rt, ok := s.runtimes[id]
	if ok {
		delete(s.runtimes, id)
	}
	s.mu.Unlock()
	if ok && rt != nil {
		rt.cancel()
	}

	row.Enabled = false
	if row.SecretRef == "" {
		row.Status = StatusUnconfigured
	} else {
		row.Status = StatusDisconnected
	}
	row.LastError = ""
	if err := s.repo.UpdateChannel(&row); err != nil {
		return err
	}
	s.broadcastChannelStatus(s.toDTO(row))
	return nil
}

func (s *Service) validateChannelBinding(row *database.BotChannel) error {
	switch row.TargetMode {
	case TargetModeAssistant:
		if row.ChatGroupID == 0 {
			return fmt.Errorf("%w: chatGroupId is required in assistant mode", ErrInvalidChannel)
		}
		if s.chats != nil {
			if _, err := s.chats.GetGroup(row.ChatGroupID); err != nil {
				return fmt.Errorf("%w: chatGroupId %d not found", ErrInvalidChannel, row.ChatGroupID)
			}
		}
	case TargetModeAgent:
		if row.DefaultProjectID == 0 {
			return fmt.Errorf("%w: defaultProjectId is required in agent mode", ErrInvalidChannel)
		}
		if s.projects != nil {
			if _, err := s.projects.Get(row.DefaultProjectID); err != nil {
				return fmt.Errorf("%w: defaultProjectId %d not found", ErrInvalidChannel, row.DefaultProjectID)
			}
		}
		if row.PromptID > 0 && s.prompts != nil {
			if _, err := s.prompts.Get(row.PromptID); err != nil {
				return fmt.Errorf("%w: promptId %d not found", ErrInvalidChannel, row.PromptID)
			}
		}
		backendID := agents.BackendID(row.DefaultBackend)
		if backendID == "" {
			backendID = s.defaultAgentBackend
		}
		if !backendID.Valid() {
			return fmt.Errorf("%w: defaultBackend is required in agent mode", ErrInvalidChannel)
		}
		row.DefaultBackend = string(backendID)
	default:
		return fmt.Errorf("%w: invalid targetMode %q", ErrInvalidChannel, row.TargetMode)
	}
	return nil
}

func normalizeTargetMode(raw string) (string, error) {
	trimmed := strings.TrimSpace(strings.ToLower(raw))
	if trimmed == "" {
		return TargetModeAssistant, nil
	}
	if trimmed != TargetModeAssistant && trimmed != TargetModeAgent {
		return "", fmt.Errorf("%w: unsupported targetMode %q", ErrInvalidChannel, raw)
	}
	return trimmed, nil
}
