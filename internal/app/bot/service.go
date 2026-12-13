package bot

import (
	"context"
	"encoding/json"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"devplatform/internal/app/chat"
	"devplatform/internal/app/database"
	"devplatform/internal/app/events"
	"devplatform/internal/app/projects"
	"devplatform/internal/app/prompts"
	"devplatform/internal/app/sessions"
	"devplatform/internal/core/agents"
	"devplatform/internal/core/channels"
)

const (
	typingInterval        = 4 * time.Second
	qrLoginTimeout        = 5 * time.Minute
	turnTimeout           = 10 * time.Minute
	defaultMaxReplyLength = 2000
	permissionModeAuto    = "auto"
)

// SecretStore abstracts reading and writing channel credentials.
type SecretStore interface {
	Set(ctx context.Context, id, value string) error
	Get(ctx context.Context, id string) (string, error)
	Delete(ctx context.Context, id string) error
	Exists(ctx context.Context, id string) (bool, error)
}

// ChatBridge abstracts the subset of chat.Service capabilities needed by assistant-mode channels.
type ChatBridge interface {
	GetGroup(id uint) (chat.ChatGroup, error)
	CreateSilentWithMeta(groupID uint, title string, modelID uint, systemPrompt string, welcomeText string, source string, botChannelID uint) (chat.Chat, error)
	Update(chatID uint, input chat.UpdateInput) (chat.Chat, error)
	Delete(chatID uint) error
	SendAndWait(ctx context.Context, chatID uint, input chat.SendInput) (chat.Message, error)
	AppendNotice(chatID uint, text string) error
	Get(id uint) (chat.Chat, error)
}

// SessionController abstracts session creation, resume, message dispatch and turn waiting
// for agent-mode channels. *sessions.Service implements it.
type SessionController interface {
	sessions.TurnObserver
	CreateWithOptions(ctx context.Context, opts sessions.CreateOptions) (sessions.CreateOutcome, error)
	Continue(ctx context.Context, projectID uint, sessionID string) (sessions.Session, error)
	Send(ctx context.Context, projectID uint, sessionID, text, model string, images ...[]agents.ImageAttachment) (sessions.Session, error)
}

// PromptReader resolves stored role prompts. *prompts.Service implements it.
type PromptReader interface {
	Get(id uint) (prompts.Prompt, error)
}

// ProjectChecker verifies target project existence. *projects.Service implements it.
type ProjectChecker interface {
	Get(id uint) (projects.Project, error)
}

type channelRuntime struct {
	cancel context.CancelFunc
	queue  chan inboundWork
}

type inboundWork struct {
	msg channels.InboundMessage
}

// Service manages external IM message channels, QR login flows, single-channel
// inbound routing (bound to either an AI Assistant or an embedded Agent session),
// and asynchronous session completion watches.
type watchEntry struct {
	gen    uint64
	cancel context.CancelFunc
}

type Service struct {
	repo                Repository
	registry            *channels.Registry
	secrets             SecretStore
	chats               ChatBridge
	sessions            SessionController
	prompts             PromptReader
	projects            ProjectChecker
	defaultAgentBackend agents.BackendID
	eventsMgr           *events.Manager
	watchWrapper        func(context.Context, func(projectID uint, sessionID string)) context.Context

	baseCtx   context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once

	mu           sync.Mutex
	runtimes     map[uint]*channelRuntime
	qrLogins     map[uint]context.CancelFunc
	qrStates     map[uint]QRLoginState
	watchSeq     uint64
	watchCancels map[string]watchEntry
}

// NewService constructs a Channel Bot Service. The defaultAgentBackend is injected
// by the composition root so generic app code stays free of concrete provider names.
func NewService(
	repo Repository,
	registry *channels.Registry,
	secretStore SecretStore,
	chatSvc ChatBridge,
	sessionCtrl SessionController,
	promptReader PromptReader,
	projectChecker ProjectChecker,
	defaultAgentBackend agents.BackendID,
	eventsMgr *events.Manager,
) *Service {
	baseCtx, cancel := context.WithCancel(context.Background())
	return &Service{
		repo:                repo,
		registry:            registry,
		secrets:             secretStore,
		chats:               chatSvc,
		sessions:            sessionCtrl,
		prompts:             promptReader,
		projects:            projectChecker,
		defaultAgentBackend: defaultAgentBackend,
		eventsMgr:           eventsMgr,
		baseCtx:             baseCtx,
		cancel:              cancel,
		runtimes:            make(map[uint]*channelRuntime),
		qrLogins:            make(map[uint]context.CancelFunc),
		qrStates:            make(map[uint]QRLoginState),
		watchCancels:        make(map[string]watchEntry),
	}
}

// OnSubscribe implements events.ChannelHandler for ChannelBot.
func (s *Service) OnSubscribe(ctx context.Context, busID string, req events.SubscribeRequest) (any, error) {
	list, err := s.ListChannels()
	if err != nil {
		return nil, err
	}
	return map[string]any{"channels": list}, nil
}

// OnUnsubscribe implements events.ChannelHandler for ChannelBot.
func (s *Service) OnUnsubscribe(ctx context.Context, busID string, channel string, targetID string) error {
	return nil
}

// StartAll resumes enabled channels with stored credentials and recovers any
// unfinished session completion watches from the previous process.
func (s *Service) StartAll() {
	rows, err := s.repo.ListChannels()
	if err == nil {
		for _, row := range rows {
			if row.Enabled && row.SecretRef != "" {
				if startErr := s.StartChannel(row.ID); startErr != nil {
					log.Printf("bot: auto-start channel %d (%s): %v", row.ID, row.Name, startErr)
				}
			}
		}
	}
	watches, err := s.repo.ListActiveWatches()
	if err == nil {
		for _, w := range watches {
			s.spawnWatch(w)
		}
	}
}

// Close gracefully stops all channel listeners, login pollers and session watches.
func (s *Service) Close(ctx context.Context) {
	s.closeOnce.Do(func() {
		s.cancel()
		s.mu.Lock()
		for _, rt := range s.runtimes {
			rt.cancel()
		}
		for _, cancelQR := range s.qrLogins {
			cancelQR()
		}
		for _, w := range s.watchCancels {
			w.cancel()
		}
		s.mu.Unlock()

		done := make(chan struct{})
		go func() {
			s.wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-ctx.Done():
		}
	})
}

func effectiveMaxReplyLength(v int) int {
	if v <= 0 {
		return defaultMaxReplyLength
	}
	return v
}

func (s *Service) loadCredentials(secretRef string) (channels.Credentials, error) {
	if s.secrets == nil || secretRef == "" {
		return channels.Credentials{}, ErrMissingCredentials
	}
	raw, err := s.secrets.Get(s.baseCtx, secretRef)
	if err != nil {
		return channels.Credentials{}, err
	}
	var creds channels.Credentials
	if err := json.Unmarshal([]byte(raw), &creds); err != nil {
		return channels.Credentials{}, err
	}
	return creds, nil
}

func (s *Service) toDTO(row database.BotChannel) Channel {
	mode := row.TargetMode
	if mode == "" {
		mode = TargetModeAssistant
	}
	return Channel{
		ID:                row.ID,
		Name:              row.Name,
		ChannelType:       row.ChannelType,
		Enabled:           row.Enabled,
		Status:            row.Status,
		LastError:         row.LastError,
		HasCredentials:    row.SecretRef != "",
		AccountID:         row.AccountID,
		TargetMode:        mode,
		ModelID:           row.ModelID,
		PromptID:          row.PromptID,
		SystemPrompt:      row.SystemPrompt,
		DefaultProjectID:  row.DefaultProjectID,
		WorktreeID:        row.WorktreeID,
		DefaultBackend:    row.DefaultBackend,
		AgentModel:        row.AgentModel,
		ChatGroupID:       row.ChatGroupID,
		ChatID:            row.ChatID,
		ActiveSessionID:   row.ActiveSessionID,
		TypingIndicator:   row.TypingIndicator,
		AutoNotify:        row.AutoNotify,
		MaxReplyLength:    effectiveMaxReplyLength(row.MaxReplyLength),
		EnableMCP:         row.EnableMCP,
		EnabledMCPServers: decodeServerList(row.EnabledMCPServers),
		LastConnectedAt:   row.LastConnectedAt,
		CreatedAt:         row.CreatedAt,
		UpdatedAt:         row.UpdatedAt,
	}
}

func encodeServerList(in []string) string {
	if len(in) == 0 {
		return "[]"
	}
	seen := make(map[string]bool, len(in))
	cleaned := make([]string, 0, len(in))
	for _, s := range in {
		t := strings.TrimSpace(s)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		cleaned = append(cleaned, t)
	}
	raw, _ := json.Marshal(cleaned)
	return string(raw)
}

func decodeServerList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func (s *Service) broadcastChannelStatus(ch Channel) {
	s.broadcastEvent(strconv.FormatUint(uint64(ch.ID), 10), "status_change", map[string]any{
		"kind":    "channel",
		"channel": ch,
	})
	s.broadcastEvent("all", "status_change", map[string]any{
		"kind":    "channel",
		"channel": ch,
	})
}

func (s *Service) broadcastQRState(state QRLoginState) {
	s.broadcastEvent(strconv.FormatUint(uint64(state.ChannelID), 10), "status_change", map[string]any{
		"kind":  "qr_login",
		"login": state,
	})
	s.broadcastEvent("all", "status_change", map[string]any{
		"kind":  "qr_login",
		"login": state,
	})
}

func (s *Service) broadcastEvent(targetID, eventType string, payload any) {
	if s.eventsMgr == nil {
		return
	}
	_ = s.eventsMgr.BroadcastPayload(events.ChannelBot, targetID, eventType, payload)
}
