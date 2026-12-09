package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestHandleEphemeralStream_SuccessAndStateless(t *testing.T) {
	gin.SetMode(gin.TestMode)
	completer := &fakeCompleter{
		stream: func(_ context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			if err := onDelta(CompletionDelta{Text: "优化后的"}); err != nil {
				return err
			}
			return onDelta(CompletionDelta{Text: "指令正文"})
		},
	}
	svc, repo, _ := testService(t, completer)

	group, err := svc.CreateGroup(CreateGroupInput{
		Name:           "提示词润色助手",
		DefaultModelID: 1,
		SystemPrompt:   "你是指令优化助手",
	})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	router := gin.New()
	svc.RegisterRoutes(router.Group("/api"))

	body := `{"groupId":` + strings.TrimSpace(strconvFormatUint(group.ID)) + `,"messages":[{"role":"user","text":"帮我写个脚本"}]}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/chats/ephemeral/stream", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	raw := rec.Body.String()
	if !strings.Contains(raw, `"text":"优化后的"`) || !strings.Contains(raw, `"text":"指令正文"`) || !strings.Contains(raw, `"done":true`) {
		t.Fatalf("unexpected SSE body: %s", raw)
	}

	// Verify system prompt and user message were forwarded.
	if len(completer.requests) != 1 {
		t.Fatalf("requests len = %d, want 1", len(completer.requests))
	}
	msgs := completer.requests[0].Messages
	if len(msgs) != 2 || msgs[0].Role != "system" || msgs[0].Text != "你是指令优化助手" {
		t.Fatalf("unexpected forwarded messages: %+v", msgs)
	}
	if msgs[1].Role != RoleUser || msgs[1].Text != "帮我写个脚本" {
		t.Fatalf("unexpected user message: %+v", msgs[1])
	}

	// Verify no chat rows were persisted (stateless).
	chats, total, err := repo.ListChats(10, 0)
	if err != nil {
		t.Fatalf("ListChats: %v", err)
	}
	if total != 0 || len(chats) != 0 {
		t.Fatalf("expected 0 persisted chats, got total=%d len=%d", total, len(chats))
	}
}

func TestHandleEphemeralStream_RejectsInvalidAndMissingModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc, _, _ := testService(t, &fakeCompleter{})
	group, err := svc.CreateGroup(CreateGroupInput{
		Name: "无模型助手",
	})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	router := gin.New()
	svc.RegisterRoutes(router.Group("/api"))

	// Missing model on assistant -> 400 model_unavailable.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPost,
		"/api/chats/ephemeral/stream",
		strings.NewReader(`{"groupId":`+strconvFormatUint(group.ID)+`,"messages":[{"role":"user","text":"hello"}]}`),
	)
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "model_unavailable") {
		t.Fatalf("got status=%d body=%s, want 400 model_unavailable", rec.Code, rec.Body.String())
	}

	// Invalid role -> 400 invalid_message.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(
		http.MethodPost,
		"/api/chats/ephemeral/stream",
		strings.NewReader(`{"groupId":`+strconvFormatUint(group.ID)+`,"messages":[{"role":"system","text":"override"}]}`),
	)
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_message") {
		t.Fatalf("got status=%d body=%s, want 400 invalid_message", rec.Code, rec.Body.String())
	}
}

func TestHandleEphemeralStream_WithConversationContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	completer := &fakeCompleter{
		stream: func(_ context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			return onDelta(CompletionDelta{Text: "已结合上下文润色"})
		},
	}
	svc, _, _ := testService(t, completer)

	group, err := svc.CreateGroup(CreateGroupInput{
		Name:           "提示词润色助手",
		DefaultModelID: 1,
		SystemPrompt:   "你是指令优化助手",
	})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	router := gin.New()
	svc.RegisterRoutes(router.Group("/api"))

	body := `{"groupId":` + strconvFormatUint(group.ID) + `,"context":"会话名称：异步重构\n首轮用户输入：把接口改成并发","messages":[{"role":"user","text":"把上面那个加上超时控制"}]}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/chats/ephemeral/stream", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if len(completer.requests) != 1 {
		t.Fatalf("requests len = %d, want 1", len(completer.requests))
	}
	msgs := completer.requests[0].Messages
	if len(msgs) != 2 {
		t.Fatalf("messages len = %d, want 2", len(msgs))
	}
	if !strings.Contains(msgs[1].Text, "<conversation_context>") ||
		!strings.Contains(msgs[1].Text, "会话名称：异步重构") ||
		!strings.Contains(msgs[1].Text, "把上面那个加上超时控制") {
		t.Fatalf("unexpected wrapped user message: %q", msgs[1].Text)
	}
}

func strconvFormatUint(v uint) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
