package chat

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
	if msgs[1].Role != RoleUser || msgs[1].Text != "请优化 <raw_prompt> 标签内的原始指令：\n<raw_prompt>\n帮我写个脚本\n</raw_prompt>" {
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
	wantText := "以下是主会话的上下文背景（仅用于理解指代词与任务背景，请勿回答其中的问题，也不要将上下文内容大段抄入最终结果）：\n" +
		"<conversation_context>\n会话名称：异步重构\n首轮用户输入：把接口改成并发\n</conversation_context>\n\n" +
		"请结合上述背景，优化 <raw_prompt> 标签内的原始指令：\n" +
		"<raw_prompt>\n把上面那个加上超时控制\n</raw_prompt>"
	if msgs[1].Text != wantText {
		t.Fatalf("unexpected wrapped user message:\n%q\nwant:\n%q", msgs[1].Text, wantText)
	}
}

func TestHandleEphemeralStream_OutlivesServerWriteTimeout(t *testing.T) {
	gin.SetMode(gin.TestMode)
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			time.Sleep(110 * time.Millisecond)
			if err := onDelta(CompletionDelta{Text: "慢速推理片段"}); err != nil {
				return err
			}
			time.Sleep(60 * time.Millisecond)
			return onDelta(CompletionDelta{Text: "完成"})
		},
	}
	svc, _, _ := testService(t, completer)
	group, err := svc.CreateGroup(CreateGroupInput{
		Name:           "慢模型助手",
		DefaultModelID: 1,
	})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	router := gin.New()
	svc.RegisterRoutes(router.Group("/api"))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	httpSrv := &http.Server{
		Handler:      router,
		WriteTimeout: 60 * time.Millisecond,
	}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() { _ = httpSrv.Close() }()

	body := `{"groupId":` + strconvFormatUint(group.ID) + `,"messages":[{"role":"user","text":"test"}]}`
	resp, err := http.Post("http://"+ln.Addr().String()+"/api/chats/ephemeral/stream", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	rawBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	raw := string(rawBytes)
	if !strings.Contains(raw, `"text":"慢速推理片段"`) || !strings.Contains(raw, `"done":true`) {
		t.Fatalf("expected full stream past 60ms WriteTimeout, got: %s", raw)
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
