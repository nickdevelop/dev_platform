package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"devplatform/internal/app/chat"
	"devplatform/internal/app/database"
	"devplatform/internal/app/sessions"
	"devplatform/internal/app/sessions/turns"
	"devplatform/internal/core/agents"
	"devplatform/internal/core/channels"
)

func (s *Service) runChannelWorker(ctx context.Context, channelID uint, queue <-chan inboundWork) {
	for {
		select {
		case <-ctx.Done():
			return
		case work := <-queue:
			s.processInboundMessage(ctx, channelID, work.msg)
		}
	}
}

func (s *Service) processInboundMessage(ctx context.Context, channelID uint, msg channels.InboundMessage) {
	row, err := s.repo.GetChannel(channelID)
	if err != nil {
		return
	}
	if row.TargetMode == "" {
		row.TargetMode = TargetModeAssistant
	}
	if err := s.repo.UpsertContextToken(channelID, msg.FromUserID, msg.ContextToken, msg.Timestamp); err != nil {
		log.Printf("bot: persist context token for channel %d: %v", channelID, err)
	}

	creds, err := s.loadCredentials(row.SecretRef)
	if err != nil {
		return
	}
	adapter, err := s.registry.Get(channels.ChannelType(row.ChannelType))
	if err != nil {
		return
	}

	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return
	}
	ctxToken := strings.TrimSpace(msg.ContextToken)
	if ctxToken == "" {
		ctxToken, _ = s.repo.GetContextToken(channelID, msg.FromUserID)
	}
	maxLen := effectiveMaxReplyLength(row.MaxReplyLength)
	log.Printf("bot: inbound channel=%d mode=%s from=%s msg_len=%d has_ctx_token=%v", channelID, row.TargetMode, msg.FromUserID, len([]rune(text)), ctxToken != "")

	sendReply := func(body string) {
		if err := adapter.SendMessage(ctx, creds, channels.OutboundMessage{
			ToUserID:     msg.FromUserID,
			GroupID:      msg.GroupID,
			ContextToken: ctxToken,
			Text:         body,
		}, maxLen); err != nil {
			log.Printf("bot: send reply on channel %d failed: %v", channelID, err)
		}
	}

	// Built-in local commands handled without spending an LLM turn.
	switch {
	case strings.EqualFold(text, "/whoami"):
		sendReply(fmt.Sprintf("当前消息标识 ID：%s", msg.FromUserID))
		return
	case strings.EqualFold(text, "/help"):
		modeLabel := "AI 助手模式"
		if row.TargetMode == TargetModeAgent {
			modeLabel = "内置 Agent 模式"
		}
		helpText := fmt.Sprintf("【%s · 消息渠道】\n当前服务模式：%s\n\n快捷命令：\n/new | new | 新建会话 - 创建并切换至全新对话/会话上下文\n/status - 查看当前渠道绑定的上下文状态\n/whoami - 查看当前消息发送方 ID\n/help - 查看帮助信息", row.Name, modeLabel)
		sendReply(helpText)
		return
	case strings.EqualFold(text, "/status"):
		sendReply(s.formatChannelStatus(row))
		return
	}

	isNewCmd, remainder := parseNewCommand(text)

	if row.TargetMode == TargetModeAgent {
		s.handleAgentInbound(ctx, &row, adapter, creds, msg.FromUserID, msg.GroupID, ctxToken, maxLen, isNewCmd, remainder, text, sendReply)
		return
	}
	s.handleAssistantInbound(ctx, &row, adapter, creds, msg.FromUserID, msg.GroupID, ctxToken, maxLen, isNewCmd, remainder, text, sendReply)
}

func (s *Service) handleAssistantInbound(
	ctx context.Context,
	row *database.BotChannel,
	adapter channels.ChannelAdapter,
	creds channels.Credentials,
	fromUserID string,
	groupID string,
	ctxToken string,
	maxLen int,
	isNewCmd bool,
	remainder string,
	rawText string,
	sendReply func(string),
) {
	if s.chats == nil {
		sendReply("渠道对话服务未就绪。")
		return
	}
	if row.ChatGroupID == 0 {
		sendReply("当前渠道尚未绑定 AI 助手，请先在平台渠道设置中选择 AI 助手。")
		return
	}

	userPrompt := rawText
	if isNewCmd {
		created, err := s.createAndBindAssistantChat(row)
		if err != nil {
			sendReply(fmt.Sprintf("新建对话失败：%v", err))
			return
		}
		s.broadcastChannelStatus(s.toDTO(*row))
		if remainder == "" {
			sendReply(fmt.Sprintf("已创建并切换至新的 AI 助手对话（#%d），请发送您的问题。", created.ID))
			return
		}
		userPrompt = remainder
	} else {
		// Validate active chat exists; lazily provision one if absent or deleted.
		needCreate := row.ChatID == 0
		if !needCreate {
			if _, err := s.chats.Get(row.ChatID); err != nil {
				needCreate = true
			}
		}
		if needCreate {
			if _, err := s.createAndBindAssistantChat(row); err != nil {
				log.Printf("bot: ensure bound chat for channel %d: %v", row.ID, err)
				sendReply(fmt.Sprintf("创建渠道对话失败：%v", err))
				return
			}
			s.broadcastChannelStatus(s.toDTO(*row))
		}
	}

	stopTyping := s.startTypingLoop(ctx, adapter, creds, fromUserID, row.TypingIndicator)
	replyMsg, sendErr := s.chats.SendAndWait(ctx, row.ChatID, chat.SendInput{
		ModelID: row.ModelID,
		Text:    userPrompt,
	})
	stopTyping()

	replyText := replyMsg.Text
	if sendErr != nil {
		replyText = fmt.Sprintf("处理消息失败：%v", sendErr)
	} else if strings.TrimSpace(replyText) == "" {
		replyText = "（已完成处理，暂无文本输出）"
	}
	sendReply(replyText)
}

func (s *Service) handleAgentInbound(
	ctx context.Context,
	row *database.BotChannel,
	adapter channels.ChannelAdapter,
	creds channels.Credentials,
	fromUserID string,
	groupID string,
	ctxToken string,
	maxLen int,
	isNewCmd bool,
	remainder string,
	rawText string,
	sendReply func(string),
) {
	if s.sessions == nil {
		sendReply("内置 Agent 会话服务未就绪。")
		return
	}
	if row.DefaultProjectID == 0 {
		sendReply("当前渠道尚未绑定目标项目，请先在平台渠道设置中选择项目与角色。")
		return
	}
	backendID := agents.BackendID(row.DefaultBackend)
	if backendID == "" {
		backendID = s.defaultAgentBackend
	}
	if !backendID.Valid() {
		sendReply("未配置可用的内置 Agent 后端。")
		return
	}

	if isNewCmd && remainder == "" {
		created, err := s.createAndBindAgentSession(ctx, row, "")
		if err != nil {
			sendReply(fmt.Sprintf("新建会话失败：%v", err))
			return
		}
		s.broadcastChannelStatus(s.toDTO(*row))
		sendReply(fmt.Sprintf("已创建并切换至新的内置 Agent 会话（ID: %s），请发送您的任务指令。", created.ID))
		return
	}

	userMessage := rawText
	if isNewCmd {
		userMessage = remainder
	}

	stopTyping := s.startTypingLoop(ctx, adapter, creds, fromUserID, row.TypingIndicator)
	defer stopTyping()

	var targetSessionID string
	var needCreate bool
	var isFirstTurn bool

	if isNewCmd || strings.TrimSpace(row.ActiveSessionID) == "" {
		needCreate = true
	} else {
		sess, err := s.sessions.Get(row.DefaultProjectID, row.ActiveSessionID)
		if err != nil {
			needCreate = true
		} else {
			if sess.Turn == turns.Running {
				sendReply(fmt.Sprintf("当前会话（%s）正在执行上一个任务，请稍候或发送 /new 开启新会话。", sess.ID))
				return
			}
			if sess.Status != sessions.SessionActive {
				resumed, cErr := s.sessions.Continue(ctx, row.DefaultProjectID, sess.ID)
				if cErr != nil {
					if errors.Is(cErr, sessions.ErrSessionNotFound) {
						needCreate = true
					} else {
						sendReply(fmt.Sprintf("恢复内置 Agent 会话失败：%v", cErr))
						return
					}
				} else {
					sess = resumed
				}
			}
			if !needCreate {
				targetSessionID = sess.ID
				// Bare /new creates an untitled session so the very next user message injects the role prompt once.
				isFirstTurn = strings.TrimSpace(sess.Title) == ""
			}
		}
	}

	if needCreate {
		payloadText := s.wrapRolePrompt(row, userMessage)
		created, err := s.createAndBindAgentSession(ctx, row, payloadText)
		if err != nil {
			sendReply(fmt.Sprintf("创建并启动内置 Agent 会话失败：%v", err))
			return
		}
		s.broadcastChannelStatus(s.toDTO(*row))
		targetSessionID = created.ID
	} else {
		payloadText := userMessage
		if isFirstTurn {
			payloadText = s.wrapRolePrompt(row, userMessage)
		}
		if _, err := s.sessions.Send(ctx, row.DefaultProjectID, targetSessionID, payloadText, row.AgentModel); err != nil {
			sendReply(fmt.Sprintf("发送任务指令失败：%v", err))
			return
		}
	}

	res, waitErr := sessions.WaitTurn(ctx, s.sessions, row.DefaultProjectID, targetSessionID, sessions.TurnWaitOptions{
		Timeout:                 turnTimeout,
		AutoResolveInteractions: true,
		AutoFormAnswer:          "当前会话由外部消息渠道发起并在后台执行，请勿挂起提问，请自主推断并输出清晰结论。",
		AutoPermissionReason:    "auto-allowed by bot channel agent execution",
	})

	if waitErr != nil || res.Status == "failed" {
		errMsg := res.Error
		if errMsg == "" && waitErr != nil {
			errMsg = waitErr.Error()
		}
		sendReply(fmt.Sprintf("执行失败（会话 %s）：%s", targetSessionID, errMsg))
		return
	}

	summary := strings.TrimSpace(res.Summary)
	if summary == "" {
		summary = fmt.Sprintf("（会话 %s 已完成执行，暂无文本输出）", targetSessionID)
	}
	sendReply(summary)
}

func (s *Service) createAndBindAssistantChat(row *database.BotChannel) (chat.Chat, error) {
	if s.chats == nil {
		return chat.Chat{}, errors.New("chat service unavailable")
	}
	if row.ChatGroupID == 0 {
		return chat.Chat{}, fmt.Errorf("%w: chatGroupId is required", ErrInvalidChannel)
	}
	group, err := s.chats.GetGroup(row.ChatGroupID)
	if err != nil {
		return chat.Chat{}, err
	}
	modelID := row.ModelID
	if modelID == 0 {
		modelID = group.DefaultModelID
	}
	title := fmt.Sprintf("Bot · %s", row.Name)
	created, err := s.chats.CreateSilentWithMeta(row.ChatGroupID, title, modelID, "", "", chat.SourceBot, row.ID)
	if err != nil {
		return chat.Chat{}, err
	}
	row.ChatID = created.ID
	if err := s.repo.UpdateChannel(row); err != nil {
		return chat.Chat{}, err
	}
	return created, nil
}

func (s *Service) createAndBindAgentSession(ctx context.Context, row *database.BotChannel, initialMessage string) (sessions.Session, error) {
	if s.sessions == nil {
		return sessions.Session{}, errors.New("session service unavailable")
	}
	if row.DefaultProjectID == 0 {
		return sessions.Session{}, fmt.Errorf("%w: defaultProjectId is required", ErrInvalidChannel)
	}
	backendID := agents.BackendID(row.DefaultBackend)
	if backendID == "" {
		backendID = s.defaultAgentBackend
	}
	if !backendID.Valid() {
		return sessions.Session{}, fmt.Errorf("%w: agent backend is not configured", ErrInvalidChannel)
	}

	outcome, err := s.sessions.CreateWithOptions(ctx, sessions.CreateOptions{
		ProjectID:      row.DefaultProjectID,
		WorktreeID:     row.WorktreeID,
		Backend:        backendID,
		Message:        initialMessage,
		Model:          strings.TrimSpace(row.AgentModel),
		Source:         chat.SourceBot,
		BotChannelID:   row.ID,
		PermissionMode: permissionModeAuto,
	})
	if err != nil {
		return sessions.Session{}, err
	}
	if outcome.MessageError != "" {
		return outcome.Session, fmt.Errorf("agent message dispatch error: %s", outcome.MessageError)
	}
	row.ActiveSessionID = outcome.Session.ID
	row.DefaultBackend = string(backendID)
	if err := s.repo.UpdateChannel(row); err != nil {
		return outcome.Session, err
	}
	return outcome.Session, nil
}

func (s *Service) wrapRolePrompt(row *database.BotChannel, message string) string {
	var roleName, roleBody string
	if row.PromptID > 0 && s.prompts != nil {
		if p, err := s.prompts.Get(row.PromptID); err == nil {
			roleName = strings.TrimSpace(p.Name)
			roleBody = strings.TrimSpace(p.Content)
		}
	}
	if roleBody == "" && strings.TrimSpace(row.SystemPrompt) != "" {
		roleName = strings.TrimSpace(row.Name)
		roleBody = strings.TrimSpace(row.SystemPrompt)
	} else if custom := strings.TrimSpace(row.SystemPrompt); custom != "" && roleBody != "" {
		roleBody = roleBody + "\n\n" + custom
	}
	if roleBody == "" {
		return message
	}
	if roleName == "" {
		roleName = "渠道角色"
	}
	safeName := strings.ReplaceAll(roleName, `"`, `'`)
	return fmt.Sprintf("<Role name=%q>\n%s\n</Role>\n\n%s", safeName, roleBody, message)
}

func (s *Service) startTypingLoop(
	ctx context.Context,
	adapter channels.ChannelAdapter,
	creds channels.Credentials,
	fromUserID string,
	enabled bool,
) func() {
	if !enabled || adapter == nil {
		return func() {}
	}
	typingCtx, cancelTyping := context.WithCancel(ctx)
	_ = adapter.SendTyping(typingCtx, creds, fromUserID, true)
	go func() {
		ticker := time.NewTicker(typingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-typingCtx.Done():
				return
			case <-ticker.C:
				_ = adapter.SendTyping(typingCtx, creds, fromUserID, true)
			}
		}
	}()
	return func() {
		cancelTyping()
		endCtx, endCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer endCancel()
		_ = adapter.SendTyping(endCtx, creds, fromUserID, false)
	}
}

// parseNewCommand checks whether text triggers a new-conversation/session command
// (/new, new, 新建会话, /reset, optionally followed by a space/colon and initial text).
func parseNewCommand(text string) (bool, string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false, ""
	}
	lower := strings.ToLower(trimmed)
	for _, cmd := range []string{"/new", "/reset", "new", "新建会话"} {
		if lower == cmd {
			return true, ""
		}
		if strings.HasPrefix(lower, cmd) {
			rest := trimmed[len(cmd):]
			if rest == "" {
				return true, ""
			}
			firstRune, size := utf8.DecodeRuneInString(rest)
			if firstRune == ' ' || firstRune == '\t' || firstRune == '\n' || firstRune == ':' || firstRune == '：' {
				return true, strings.TrimSpace(rest[size:])
			}
		}
	}
	return false, ""
}

func (s *Service) formatChannelStatus(row database.BotChannel) string {
	if row.TargetMode == TargetModeAgent {
		sessionLabel := "尚未创建（发送首条消息自动创建）"
		if row.ActiveSessionID != "" {
			sessionLabel = row.ActiveSessionID
		}
		return fmt.Sprintf("【%s 状态】\n服务模式：内置 Agent 模式（自动放行）\n项目 ID：%d\n当前会话：%s", row.Name, row.DefaultProjectID, sessionLabel)
	}
	chatLabel := "尚未创建（发送首条消息自动创建）"
	if row.ChatID > 0 {
		chatLabel = fmt.Sprintf("#%d", row.ChatID)
	}
	return fmt.Sprintf("【%s 状态】\n服务模式：AI 助手模式\n助手 ID：%d\n当前对话：%s", row.Name, row.ChatGroupID, chatLabel)
}
