package bot

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"devplatform/internal/app/chat"
	"devplatform/internal/app/database"
	"devplatform/internal/app/sessions"
	"devplatform/internal/core/channels"
)

// SetWatchContextWrapper configures how PolicyForChat attaches asynchronous session watch callbacks
// to chat execution contexts without coupling bot to platformtools directly.
func (s *Service) SetWatchContextWrapper(wrapper func(context.Context, func(projectID uint, sessionID string)) context.Context) {
	s.watchWrapper = wrapper
}

// PolicyForChat implements chat.ToolPolicyResolver: it enforces the bot channel's
// own MCP selection overrides in assistant mode and attaches asynchronous session
// watch callbacks when AutoNotify is enabled.
func (s *Service) PolicyForChat(chatID uint) (chat.ToolPolicy, bool) {
	if chatID == 0 {
		return chat.ToolPolicy{}, false
	}
	ch, err := s.repo.GetChannelByChatID(chatID)
	if err != nil {
		return chat.ToolPolicy{}, false
	}
	enableMCP := ch.EnableMCP
	mcpServers := decodeServerList(ch.EnabledMCPServers)
	policy := chat.ToolPolicy{
		OverrideEnableMCP:  &enableMCP,
		OverrideMCPServers: mcpServers,
	}
	if ch.AutoNotify {
		channelID := ch.ID
		wrapper := s.watchWrapper
		policy.WrapContext = func(base context.Context) context.Context {
			if wrapper == nil {
				return base
			}
			return wrapper(base, func(projectID uint, sessionID string) {
				if sessionID == "" || projectID == 0 {
					return
				}
				userID, _, _ := s.repo.LatestUserForChannel(channelID)
				s.WatchSession(channelID, userID, projectID, sessionID)
			})
		}
	}
	return policy, true
}

// WatchSession registers an asynchronous turn monitor so the originating
// channel receives a completion/failure summary when a background session settles.
func (s *Service) WatchSession(channelID uint, externalUserID string, projectID uint, sessionID string) {
	if s.sessions == nil || channelID == 0 || projectID == 0 || sessionID == "" {
		return
	}
	watch, err := s.repo.UpsertSessionWatch(database.BotSessionWatch{
		ChannelID:      channelID,
		ExternalUserID: externalUserID,
		ProjectID:      projectID,
		SessionID:      sessionID,
		WatchChannelID: channelID,
		Status:         WatchWatching,
	})
	if err != nil {
		log.Printf("bot: persist session watch (%s): %v", sessionID, err)
		return
	}
	s.spawnWatch(watch)
}

func (s *Service) spawnWatch(watch database.BotSessionWatch) {
	if s.sessions == nil {
		return
	}
	key := fmt.Sprintf("%d:%s", watch.ChannelID, watch.SessionID)

	s.mu.Lock()
	if prev, ok := s.watchCancels[key]; ok {
		prev.cancel()
	}
	s.watchSeq++
	gen := s.watchSeq
	watchCtx, cancel := context.WithTimeout(s.baseCtx, turnTimeout)
	s.watchCancels[key] = watchEntry{gen: gen, cancel: cancel}
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			cancel()
			s.mu.Lock()
			if cur, ok := s.watchCancels[key]; ok && cur.gen == gen {
				delete(s.watchCancels, key)
			}
			s.mu.Unlock()
		}()

		res, err := sessions.WaitTurn(watchCtx, s.sessions, watch.ProjectID, watch.SessionID, sessions.TurnWaitOptions{
			Timeout:                 turnTimeout,
			AutoResolveInteractions: true,
			AutoFormAnswer:          "当前会话由外部消息渠道发起并在后台执行，请勿挂起提问，请自主推断并输出清晰结论。",
			AutoPermissionReason:    "auto-allowed by bot channel execution",
		})

		var notice string
		if err != nil || res.Status == "failed" {
			errMsg := res.Error
			if errMsg == "" && err != nil {
				errMsg = err.Error()
			}
			_ = s.repo.MarkWatchStatus(watch.ID, WatchFailed, errMsg)
			notice = fmt.Sprintf("❌ 会话 `%s` 执行异常：%s", watch.SessionID, errMsg)
		} else {
			_ = s.repo.MarkWatchStatus(watch.ID, WatchNotified, "")
			summary := strings.TrimSpace(res.Summary)
			if len([]rune(summary)) > 1500 {
				runes := []rune(summary)
				summary = string(runes[:1500]) + "\n...(内容过长，可在平台查看完整会话)"
			}
			if summary == "" {
				summary = "执行已完成。"
			}
			notice = fmt.Sprintf("✅ 会话 `%s` 执行完成：\n\n%s", watch.SessionID, summary)
		}

		row, gErr := s.repo.GetChannel(watch.ChannelID)
		if gErr != nil {
			return
		}
		if row.ChatID > 0 && s.chats != nil {
			_ = s.chats.AppendNotice(row.ChatID, notice)
		}

		if !row.Enabled || row.SecretRef == "" || !row.AutoNotify {
			return
		}
		creds, cErr := s.loadCredentials(row.SecretRef)
		if cErr != nil {
			return
		}
		adapter, aErr := s.registry.Get(channels.ChannelType(row.ChannelType))
		if aErr != nil {
			return
		}
		targetUser := watch.ExternalUserID
		ctxToken, _ := s.repo.GetContextToken(row.ID, targetUser)
		if targetUser == "" {
			targetUser, ctxToken, _ = s.repo.LatestUserForChannel(row.ID)
		}
		if targetUser == "" {
			return
		}
		maxLen := effectiveMaxReplyLength(row.MaxReplyLength)
		sendCtx, sendCancel := context.WithTimeout(s.baseCtx, 30*time.Second)
		defer sendCancel()
		if err := adapter.SendMessage(sendCtx, creds, channels.OutboundMessage{
			ToUserID:     targetUser,
			ContextToken: ctxToken,
			Text:         notice,
		}, maxLen); err != nil {
			log.Printf("bot: push watch result for session %s on channel %d: %v", watch.SessionID, row.ID, err)
		}
	}()
}
