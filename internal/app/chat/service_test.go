package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCreateStreamsPersistsAndGeneratesTitle(t *testing.T) {
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			_ = onDelta(CompletionDelta{Reasoning: "think"})
			_ = onDelta(CompletionDelta{Text: "Hel"})
			_ = onDelta(CompletionDelta{Text: "lo", Usage: &Usage{Input: 11, Output: 5}})
			return nil
		},
		complete: func(ctx context.Context, req CompletionRequest, max int) (string, *Usage, error) {
			return "自动标题", nil, nil
		},
	}
	service, repo, _ := testService(t, completer)

	chat, err := service.Create(context.Background(), CreateInput{ModelID: 1, Text: "帮我写一个标题"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitIdle(t, repo, chat.ID)
	waitForTitle(t, repo, chat.ID, "自动标题")

	messages, err := repo.ListMessages(chat.ID)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("messages = %+v, want user + assistant", messages)
	}
	if messages[0].Role != RoleUser || messages[0].Text != "帮我写一个标题" {
		t.Fatalf("user message = %+v", messages[0])
	}
	assistant := messages[1]
	if assistant.Status != StatusComplete || assistant.Text != "Hello" || assistant.Reasoning != "think" {
		t.Fatalf("assistant = %+v", assistant)
	}
	if assistant.Usage == nil || assistant.Usage.Input != 11 || assistant.Usage.Output != 5 {
		t.Fatalf("usage = %+v", assistant.Usage)
	}
}

func TestStopKeepsPartialAnswer(t *testing.T) {
	started := make(chan struct{})
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			_ = onDelta(CompletionDelta{Text: "partial"})
			close(started)
			<-ctx.Done()
			return ctx.Err()
		},
	}
	service, repo, _ := testService(t, completer)
	chat, err := service.Create(context.Background(), CreateInput{ModelID: 1, Text: "hello"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	<-started
	if err := service.Stop(chat.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	waitIdle(t, repo, chat.ID)

	messages, _ := repo.ListMessages(chat.ID)
	if len(messages) != 2 {
		t.Fatalf("messages = %+v", messages)
	}
	assistant := messages[1]
	if assistant.Status != StatusCancelled {
		t.Fatalf("status = %q, want cancelled", assistant.Status)
	}
	if assistant.Text != "partial" {
		t.Fatalf("text = %q, want partial", assistant.Text)
	}
}

func TestRenameDuringGenerationIsNotOverwritten(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
			}
			return onDelta(CompletionDelta{Text: "done"})
		},
	}
	service, repo, _ := testService(t, completer)
	chat, err := service.Create(context.Background(), CreateInput{ModelID: 1, Text: "hello"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	<-started
	title := "生成中改名"
	if _, err := service.Update(chat.ID, UpdateInput{Title: &title}); err != nil {
		t.Fatalf("Update during generation: %v", err)
	}
	close(release)
	waitIdle(t, repo, chat.ID)
	loaded, err := repo.GetChat(chat.ID)
	if err != nil {
		t.Fatalf("GetChat: %v", err)
	}
	if loaded.Title != title {
		t.Fatalf("title = %q, want the manual title %q", loaded.Title, title)
	}
}

func TestConcurrentSendIsRejected(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			_ = onDelta(CompletionDelta{Text: "first"})
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
			}
			return nil
		},
	}
	service, repo, _ := testService(t, completer)
	chat, err := service.Create(context.Background(), CreateInput{ModelID: 1, Text: "hello"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	<-started
	if _, err := service.Send(context.Background(), chat.ID, SendInput{Text: "again"}); !errors.Is(err, ErrChatBusy) {
		t.Fatalf("Send while running = %v, want ErrChatBusy", err)
	}
	close(release)
	waitIdle(t, repo, chat.ID)
}

func TestEditTruncatesLaterMessages(t *testing.T) {
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			return onDelta(CompletionDelta{Text: "answer"})
		},
	}
	service, repo, _ := testService(t, completer)
	chat, err := service.Create(context.Background(), CreateInput{ModelID: 1, Text: "first"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitIdle(t, repo, chat.ID)
	if _, err := service.Send(context.Background(), chat.ID, SendInput{Text: "second"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitIdle(t, repo, chat.ID)

	before, _ := repo.ListMessages(chat.ID)
	if len(before) != 4 {
		t.Fatalf("before edit = %d messages, want 4", len(before))
	}
	edited, err := service.EditAndResend(context.Background(), chat.ID, before[0].ID, EditInput{Text: "edited"})
	if err != nil {
		t.Fatalf("EditAndResend: %v", err)
	}
	waitIdle(t, repo, chat.ID)
	messages, _ := repo.ListMessages(chat.ID)
	if len(messages) != 2 {
		t.Fatalf("after edit = %+v, want 2 messages", messages)
	}
	if messages[0].Text != "edited" || messages[0].Role != RoleUser {
		t.Fatalf("edited user = %+v", messages[0])
	}
	if messages[1].Status != StatusComplete {
		t.Fatalf("assistant = %+v", messages[1])
	}
	if edited.Title != "edited" {
		t.Fatalf("title = %q, want the updated fallback", edited.Title)
	}
}

func TestRegenerateReplacesOnlyAssistant(t *testing.T) {
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			return onDelta(CompletionDelta{Text: "answer"})
		},
	}
	service, repo, _ := testService(t, completer)
	chat, err := service.Create(context.Background(), CreateInput{ModelID: 1, Text: "hello"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitIdle(t, repo, chat.ID)
	before, _ := repo.ListMessages(chat.ID)

	if _, err := service.Regenerate(context.Background(), chat.ID); err != nil {
		t.Fatalf("Regenerate: %v", err)
	}
	waitIdle(t, repo, chat.ID)
	after, _ := repo.ListMessages(chat.ID)
	if len(after) != 2 {
		t.Fatalf("after regenerate = %+v", after)
	}
	if after[0].ID != before[0].ID || after[1].ID == before[1].ID {
		t.Fatalf("regenerate did not preserve user and replace assistant: before=%+v after=%+v", before, after)
	}
	if after[1].Status != StatusComplete {
		t.Fatalf("assistant = %+v", after[1])
	}
}

func TestUpdateAndDelete(t *testing.T) {
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			return onDelta(CompletionDelta{Text: "ok"})
		},
	}
	service, repo, resolver := testService(t, completer)
	chat, err := service.Create(context.Background(), CreateInput{ModelID: 1, Text: "hello"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitIdle(t, repo, chat.ID)

	title := "手动标题"
	updated, err := service.Update(chat.ID, UpdateInput{Title: &title})
	if err != nil {
		t.Fatalf("Update title: %v", err)
	}
	if updated.Title != title {
		t.Fatalf("title = %q", updated.Title)
	}
	if _, err := service.Update(chat.ID, UpdateInput{Title: stringPtr("")}); !errors.Is(err, ErrInvalidTitle) {
		t.Fatalf("empty title = %v, want ErrInvalidTitle", err)
	}
	badModel := uint(99)
	if _, err := service.Update(chat.ID, UpdateInput{ModelID: &badModel}); !errors.Is(err, ErrModelUnavailable) {
		t.Fatalf("bad model = %v, want ErrModelUnavailable", err)
	}

	resolver.mu.Lock()
	resolver.models[2] = resolver.models[1]
	model := resolver.models[2]
	model.ID = 2
	model.Name = "Second Model"
	resolver.models[2] = model
	resolver.mu.Unlock()
	updated, err = service.Update(chat.ID, UpdateInput{ModelID: uintPtr(2)})
	if err != nil {
		t.Fatalf("Update model: %v", err)
	}
	if updated.ModelID != 2 || updated.ModelName != "Second Model" {
		t.Fatalf("updated model = %+v", updated)
	}

	if err := service.Delete(chat.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := service.Get(chat.ID); !errors.Is(err, ErrChatNotFound) {
		t.Fatalf("Get after delete = %v", err)
	}
}

func TestValidation(t *testing.T) {
	completer := &fakeCompleter{}
	service, repo, resolver := testService(t, completer)

	if _, err := service.Create(context.Background(), CreateInput{ModelID: 1}); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("empty message = %v", err)
	}
	tooMany := make([]ImageAttachment, MaxImages+1)
	if _, err := service.Create(context.Background(), CreateInput{ModelID: 1, Images: tooMany}); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("too many images = %v", err)
	}
	if _, err := service.Create(context.Background(), CreateInput{ModelID: 1, Images: []ImageAttachment{{
		MediaType: "text/plain", Data: "aGVsbG8=",
	}}}); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("bad media type = %v", err)
	}
	if _, err := service.Create(context.Background(), CreateInput{ModelID: 1, Images: []ImageAttachment{{
		MediaType: "image/png", Data: "not-base64",
	}}}); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("bad base64 = %v", err)
	}

	resolver.mu.Lock()
	model := resolver.models[1]
	model.SupportsImage = false
	resolver.models[1] = model
	resolver.mu.Unlock()
	if _, err := service.Create(context.Background(), CreateInput{
		ModelID: 1,
		Images:  []ImageAttachment{{MediaType: "image/png", Data: "aGVsbG8="}},
	}); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("unsupported image = %v", err)
	}

	// A valid text message still works and a fresh start recovers pending rows.
	chat, err := service.Create(context.Background(), CreateInput{ModelID: 1, Text: "ok"})
	if err != nil {
		t.Fatalf("valid create: %v", err)
	}
	waitIdle(t, repo, chat.ID)
}

func TestNormalizeInputAcceptsDataURLAndReencodes(t *testing.T) {
	text, images, err := normalizeInput("hi", []ImageAttachment{{
		Name:      "a.png",
		MediaType: "IMAGE/PNG",
		Data:      "data:image/png;base64,aGVsbG8=",
	}})
	if err != nil {
		t.Fatalf("normalizeInput: %v", err)
	}
	if text != "hi" || len(images) != 1 {
		t.Fatalf("normalizeInput = %q %+v", text, images)
	}
	if images[0].MediaType != "image/png" || images[0].Data != "aGVsbG8=" || images[0].Size != 5 {
		t.Fatalf("normalized image = %+v", images[0])
	}
}

func TestSanitizeGeneratedTitle(t *testing.T) {
	if got := sanitizeGeneratedTitle("\n“标题：自动标题。”\n"); got != "自动标题。" && got != "自动标题" {
		t.Fatalf("sanitize = %q", got)
	}
	long := strings.Repeat("问", 50)
	if got := sanitizeGeneratedTitle(long); len([]rune(got)) != 41 {
		t.Fatalf("long title = %q (%d runes)", got, len([]rune(got)))
	}
}

func waitForTitle(t *testing.T, repo Repository, chatID uint, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		chat, err := repo.GetChat(chatID)
		if err != nil {
			t.Fatalf("GetChat: %v", err)
		}
		if chat.Title == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	chat, _ := repo.GetChat(chatID)
	t.Fatalf("title = %q, want %q", chat.Title, want)
}

func stringPtr(value string) *string { return &value }
func uintPtr(value uint) *uint       { return &value }

type fakeToolExecutor struct {
	executed []string
}

func (f *fakeToolExecutor) Definitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Type: "function",
			Function: FunctionSchema{
				Name:        "platform_list_projects",
				Description: "查询项目",
			},
		},
	}
}

func (f *fakeToolExecutor) Execute(ctx context.Context, name string, args string) (string, error) {
	f.executed = append(f.executed, name)
	if name == "platform_list_projects" {
		return `[{"id":1,"name":"test-project"}]`, nil
	}
	return "", errors.New("unknown tool")
}

func TestChatGenerationWithPlatformTools(t *testing.T) {
	fakeTools := &fakeToolExecutor{}
	step := 0
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			if len(req.Tools) > 0 {
				if step == 0 {
					step++
					_ = onDelta(CompletionDelta{
						ToolCalls: []ToolCall{
							{ID: "call_1", Name: "platform_list_projects", Arguments: "{}"},
						},
					})
					return nil
				}
				_ = onDelta(CompletionDelta{Text: "发现项目: test-project"})
				return nil
			}
			_ = onDelta(CompletionDelta{Text: "纯文本回复"})
			return nil
		},
	}

	service, repo, _ := testService(t, completer, WithToolExecutor(fakeTools))

	// 创建开启平台管理的助手
	groupA, err := service.CreateGroup(CreateGroupInput{
		Name:                "平台管家",
		EnablePlatformTools: true,
		MaxToolSteps:        5,
	})
	if err != nil {
		t.Fatalf("CreateGroup A: %v", err)
	}

	// 创建未开启平台管理的助手
	groupB, err := service.CreateGroup(CreateGroupInput{
		Name:                "普通助手",
		EnablePlatformTools: false,
	})
	if err != nil {
		t.Fatalf("CreateGroup B: %v", err)
	}

	// 1. 在 groupA 下创建对话并发送消息
	chatA, err := service.Create(context.Background(), CreateInput{
		GroupID: &groupA.ID,
		ModelID: 1,
		Text:    "查项目",
	})
	if err != nil {
		t.Fatalf("Create chatA: %v", err)
	}
	waitIdle(t, repo, chatA.ID)

	if len(fakeTools.executed) != 1 || fakeTools.executed[0] != "platform_list_projects" {
		t.Fatalf("expected tool execution [platform_list_projects], got %+v", fakeTools.executed)
	}
	msgsA, _ := repo.ListMessages(chatA.ID)
	if len(msgsA) != 2 || !strings.Contains(msgsA[1].Text, "发现项目: test-project") {
		t.Fatalf("expected final assistant answer containing tool result, got %+v", msgsA)
	}

	// 2. 在 groupB 下创建对话并发送消息
	chatB, err := service.Create(context.Background(), CreateInput{
		GroupID: &groupB.ID,
		ModelID: 1,
		Text:    "你好",
	})
	if err != nil {
		t.Fatalf("Create chatB: %v", err)
	}
	waitIdle(t, repo, chatB.ID)

	msgsB, _ := repo.ListMessages(chatB.ID)
	if len(msgsB) != 2 || msgsB[1].Text != "纯文本回复" {
		t.Fatalf("expected normal text reply for groupB, got %+v", msgsB)
	}
}

func TestCreateSilentSendAndWaitWithToolPolicy(t *testing.T) {
	step := 0
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			if step == 0 {
				step++
				if len(req.Tools) != 1 || req.Tools[0].Function.Name != "platform_list_projects" {
					return errors.New("expected policy tool platform_list_projects")
				}
				return onDelta(CompletionDelta{
					ToolCalls: []ToolCall{{ID: "c1", Name: "platform_list_projects", Arguments: `{}`}},
				})
			}
			return onDelta(CompletionDelta{Text: "Bot 同步回复完成"})
		},
	}
	policyTools := &fakeToolExecutor{}
	var policyChatID uint
	service, repo, _ := testService(
		t,
		completer,
		WithToolPolicyResolver(func(chatID uint) (ToolPolicy, bool) {
			if chatID == policyChatID {
				return ToolPolicy{
					Executor:          policyTools,
					MaxSteps:          4,
					ExtraSystemPrompt: "你是渠道 Bot",
					ModelID:           1,
				}, true
			}
			return ToolPolicy{}, false
		}),
	)

	group, err := service.CreateGroup(CreateGroupInput{Name: "Bot 渠道"})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	created, err := service.CreateSilent(group.ID, "微信 · 默认", 0, "", "已连接微信")
	if err != nil {
		t.Fatalf("CreateSilent: %v", err)
	}
	policyChatID = created.ID

	reply, err := service.SendAndWait(context.Background(), created.ID, SendInput{Text: "帮我查状态"})
	if err != nil {
		t.Fatalf("SendAndWait: %v", err)
	}
	if reply.Text != "Bot 同步回复完成" {
		t.Fatalf("unexpected reply text: %q", reply.Text)
	}
	if len(policyTools.executed) != 1 || policyTools.executed[0] != "platform_list_projects" {
		t.Fatalf("expected policy tool execution, got %+v", policyTools.executed)
	}
	if err := service.AppendNotice(created.ID, "会话已完成通知"); err != nil {
		t.Fatalf("AppendNotice: %v", err)
	}
	msgs, _ := repo.ListMessages(created.ID)
	if len(msgs) != 4 {
		t.Fatalf("expected 4 messages (welcome + user + assistant + notice), got %d", len(msgs))
	}
}

func TestBotChatsIsolatedFromDefaultAndGroupListing(t *testing.T) {
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			return onDelta(CompletionDelta{Text: "ok"})
		},
	}
	service, repo, _ := testService(t, completer)

	group, err := service.CreateGroup(CreateGroupInput{
		Name:           "研发助手",
		DefaultModelID: 1,
		SystemPrompt:   "你是研发助手",
	})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	normalChat, err := service.Create(context.Background(), CreateInput{
		GroupID: &group.ID,
		ModelID: 1,
		Text:    "快捷助手普通对话",
	})
	if err != nil {
		t.Fatalf("Create normalChat: %v", err)
	}
	waitIdle(t, repo, normalChat.ID)

	botChat1, err := service.CreateSilentWithMeta(group.ID, "微信渠道 · 对话 1", 0, "", "", SourceBot, 10)
	if err != nil {
		t.Fatalf("CreateSilentWithMeta 1: %v", err)
	}
	if botChat1.Source != SourceBot || botChat1.BotChannelID != 10 || botChat1.ModelID != 1 || botChat1.SystemPrompt != "你是研发助手" {
		t.Fatalf("unexpected botChat1: %+v", botChat1)
	}
	_, err = service.CreateSilentWithMeta(group.ID, "企微渠道 · 对话 2", 0, "", "", SourceBot, 20)
	if err != nil {
		t.Fatalf("CreateSilentWithMeta 2: %v", err)
	}

	// Default List and ListByGroup must exclude source=bot chats.
	allDefault, totalDefault, err := service.List(50, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if totalDefault != 1 || len(allDefault) != 1 || allDefault[0].ID != normalChat.ID {
		t.Fatalf("default List leaked bot chats: total=%d chats=%+v", totalDefault, allDefault)
	}

	byGroup, totalGroup, err := service.ListByGroup(group.ID, 50, 0)
	if err != nil {
		t.Fatalf("ListByGroup: %v", err)
	}
	if totalGroup != 1 || len(byGroup) != 1 || byGroup[0].ID != normalChat.ID {
		t.Fatalf("ListByGroup leaked bot chats: total=%d chats=%+v", totalGroup, byGroup)
	}

	// Explicit source=bot queries return channel-bound bot chats.
	botAll, totalBotAll, err := service.ListFiltered(ListFilter{Source: SourceBot, Limit: 50})
	if err != nil || totalBotAll != 2 || len(botAll) != 2 {
		t.Fatalf("source=bot failed: total=%d len=%d err=%v", totalBotAll, len(botAll), err)
	}
	botCh10, totalCh10, err := service.ListFiltered(ListFilter{Source: SourceBot, BotChannelID: 10, Limit: 50})
	if err != nil || totalCh10 != 1 || len(botCh10) != 1 || botCh10[0].ID != botChat1.ID {
		t.Fatalf("source=bot&channelId=10 failed: total=%d chats=%+v err=%v", totalCh10, botCh10, err)
	}
}

func TestCreateForwardsImagesToCompleter(t *testing.T) {
	var captured []CompletionMessage
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			captured = append([]CompletionMessage(nil), req.Messages...)
			return onDelta(CompletionDelta{Text: "看到图片了"})
		},
	}
	service, repo, _ := testService(t, completer)

	created, err := service.Create(context.Background(), CreateInput{
		ModelID: 1,
		Text:    "请分析这张图片",
		Images: []ImageAttachment{
			{ID: "img-1", Name: "screen.png", MediaType: "image/png", Data: "aGVsbG8=", Size: 5},
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitIdle(t, repo, created.ID)

	if len(captured) != 1 {
		t.Fatalf("captured messages = %d, want 1", len(captured))
	}
	if len(captured[0].Images) != 1 {
		t.Fatalf("captured images = %d, want 1", len(captured[0].Images))
	}
	if captured[0].Images[0].MediaType != "image/png" || captured[0].Images[0].Data != "aGVsbG8=" {
		t.Fatalf("forwarded image mismatch: %+v", captured[0].Images[0])
	}
}

type stubToolExecutor struct{}

func (s *stubToolExecutor) Definitions() []ToolDefinition {
	return []ToolDefinition{{
		Type:     "function",
		Function: FunctionSchema{Name: "platform_list_projects", Description: "list"},
	}}
}

func (s *stubToolExecutor) Execute(_ context.Context, _ string, _ string) (string, error) {
	return "[]", nil
}

func TestWithPlatformToolsGateDisablesPlatformTools(t *testing.T) {
	var seenTools []ToolDefinition
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			seenTools = append([]ToolDefinition(nil), req.Tools...)
			return onDelta(CompletionDelta{Text: "done"})
		},
	}

	gateOpen := false
	service, repo, _ := testService(t, completer,
		WithToolExecutor(&stubToolExecutor{}),
		WithPlatformToolsGate(func() bool { return gateOpen }),
	)
	group, err := service.CreateGroup(CreateGroupInput{
		Name:                "工具测试助手",
		DefaultModelID:      1,
		EnablePlatformTools: true,
	})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	gid := group.ID

	// Gate closed -> platform tools suppressed even when group.EnablePlatformTools is true.
	c1, err := service.Create(context.Background(), CreateInput{GroupID: &gid, ModelID: 1, Text: "hi"})
	if err != nil {
		t.Fatalf("Create 1: %v", err)
	}
	waitIdle(t, repo, c1.ID)
	if len(seenTools) != 0 {
		t.Fatalf("expected 0 tools when platformToolsGate=false, got %+v", seenTools)
	}

	// Gate opened -> platform tools active.
	gateOpen = true
	seenTools = nil
	c2, err := service.Create(context.Background(), CreateInput{GroupID: &gid, ModelID: 1, Text: "hi2"})
	if err != nil {
		t.Fatalf("Create 2: %v", err)
	}
	waitIdle(t, repo, c2.ID)
	if len(seenTools) != 1 || seenTools[0].Function.Name != "platform_list_projects" {
		t.Fatalf("expected platform_list_projects when platformToolsGate=true, got %+v", seenTools)
	}
}
