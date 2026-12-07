package acp

import (
	"encoding/json"
	"testing"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"

	"devplatform/internal/core/agents"
)

func TestEventNormalizer_StreamingThinkingAndEndTurn(t *testing.T) {
	currentTime := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	now := func() time.Time { return currentTime }

	norm := NewEventNormalizer(agents.BackendAgy, "inst-1", "ses-1", now, nil)
	norm.SetModel("gemini-2.5-pro")
	norm.StartTurn("turn-1")

	// 1. user_message_chunk must be silently consumed.
	if evs := norm.NormalizeUpdate(acpsdk.UpdateUserMessageText("hi")); len(evs) != 0 {
		t.Fatalf("expected 0 events for user_message_chunk, got %+v", evs)
	}

	// 2. agent_thought_chunk accumulates without emitting until flushed.
	if evs := norm.NormalizeUpdate(acpsdk.UpdateAgentThoughtText("step 1; ")); len(evs) != 0 {
		t.Fatalf("expected 0 events while thinking streams, got %+v", evs)
	}
	currentTime = currentTime.Add(250 * time.Millisecond)
	if evs := norm.NormalizeUpdate(acpsdk.UpdateAgentThoughtText("step 2")); len(evs) != 0 {
		t.Fatalf("expected 0 events while thinking streams, got %+v", evs)
	}

	// 3. agent_message_chunk flushes settled thinking first, then emits non-final delta.
	currentTime = currentTime.Add(250 * time.Millisecond)
	evs := norm.NormalizeUpdate(acpsdk.UpdateAgentMessageText("Hello "))
	if len(evs) != 2 {
		t.Fatalf("expected 2 events (thinking + message), got %d: %+v", len(evs), evs)
	}
	if evs[0].Type != agents.EventThinking || !evs[0].Thinking.Final || evs[0].Thinking.Text != "step 1; step 2" || evs[0].Thinking.DurationMs != 500 {
		t.Fatalf("unexpected thinking event: %+v", evs[0])
	}
	if evs[1].Type != agents.EventMessage || evs[1].Message.Final || evs[1].Message.Text != "Hello " {
		t.Fatalf("unexpected message event: %+v", evs[1])
	}
	if evs[1].Message.Model == nil || evs[1].Message.Model.ID != "gemini-2.5-pro" {
		t.Fatalf("unexpected message model: %+v", evs[1].Message.Model)
	}

	_ = norm.NormalizeUpdate(acpsdk.UpdateAgentMessageText("World!"))

	// 4. EndTurn produces final message with accumulated snapshot, usage, and TurnEnded.
	thought := int64(12)
	cacheRead := int64(30)
	endEvs := norm.EndTurn(agents.TurnCompleted, &acpsdk.Usage{
		InputTokens:      100,
		OutputTokens:     40,
		ThoughtTokens:    &thought,
		CachedReadTokens: &cacheRead,
	})
	if len(endEvs) != 2 {
		t.Fatalf("expected 2 end events, got %d: %+v", len(endEvs), endEvs)
	}
	finalMsg := endEvs[0]
	if finalMsg.Type != agents.EventMessage || !finalMsg.Message.Final || finalMsg.Message.Text != "Hello World!" {
		t.Fatalf("unexpected final message: %+v", finalMsg)
	}
	if finalMsg.Message.Usage == nil || finalMsg.Message.Usage.Input != 100 || finalMsg.Message.Usage.Output != 40 || finalMsg.Message.Usage.Reasoning != 12 || finalMsg.Message.Usage.CacheRead != 30 {
		t.Fatalf("unexpected usage: %+v", finalMsg.Message.Usage)
	}
	if endEvs[1].Type != agents.EventTurn || endEvs[1].Turn.Phase != agents.TurnEnded || endEvs[1].Turn.Outcome != agents.TurnCompleted {
		t.Fatalf("unexpected turn end event: %+v", endEvs[1])
	}
}

func TestEventNormalizer_ToolCallsAndStatusGuard(t *testing.T) {
	norm := NewEventNormalizer(agents.BackendAgy, "inst-1", "ses-1", nil, nil)
	norm.StartTurn("turn-1")

	// ToolCall preserves Name over Title so question tools pass DeliveryGate/ClassifyTool.
	toolName := "ask_question"
	evs := norm.NormalizeUpdate(acpsdk.SessionUpdate{
		ToolCall: &acpsdk.SessionUpdateToolCall{
			ToolCallId: "call_1",
			Name:       &toolName,
			Title:      "Run ask_question",
			RawInput:   json.RawMessage(`{"questions":[{"question":"cats or dogs?"}]}`),
		},
	})
	if len(evs) != 1 || evs[0].Type != agents.EventToolCall || evs[0].ToolCall.Name != "ask_question" {
		t.Fatalf("unexpected tool call events: %+v", evs)
	}

	// ToolCallUpdate in_progress must be dropped by status guard.
	evs = norm.NormalizeUpdate(acpsdk.SessionUpdate{
		ToolCallUpdate: &acpsdk.SessionToolCallUpdate{
			ToolCallId: "call_2",
			Status:     acpsdk.PatchSet(acpsdk.ToolCallStatusInProgress),
			RawOutput:  acpsdk.PatchSet(json.RawMessage(`{}`)),
		},
	})
	if len(evs) != 0 {
		t.Fatalf("expected in_progress update to be dropped, got %+v", evs)
	}

	// ToolCallUpdate completed falls back to Content when RawOutput is empty/{}.
	evs = norm.NormalizeUpdate(acpsdk.SessionUpdate{
		ToolCallUpdate: &acpsdk.SessionToolCallUpdate{
			ToolCallId: "call_2",
			Status:     acpsdk.PatchSet(acpsdk.ToolCallStatusCompleted),
			RawOutput:  acpsdk.PatchSet(json.RawMessage(`{}`)),
			Content:    acpsdk.PatchSet([]acpsdk.ToolCallContent{acpsdk.ToolDiffContent("/tmp/a.txt", "hello")}),
		},
	})
	if len(evs) != 1 || evs[0].Type != agents.EventToolResult || evs[0].ToolResult.IsError {
		t.Fatalf("expected completed tool result, got %+v", evs)
	}
	if evs[0].ToolResult.Output == "" || evs[0].ToolResult.Output == "{}" {
		t.Fatalf("expected diff content output, got %q", evs[0].ToolResult.Output)
	}

	// ToolCallUpdate failed sets IsError=true.
	evs = norm.NormalizeUpdate(acpsdk.SessionUpdate{
		ToolCallUpdate: &acpsdk.SessionToolCallUpdate{
			ToolCallId: "call_3",
			Status:     acpsdk.PatchSet(acpsdk.ToolCallStatusFailed),
			RawOutput:  acpsdk.PatchSet(json.RawMessage(`"boom"`)),
		},
	})
	if len(evs) != 1 || !evs[0].ToolResult.IsError || evs[0].ToolResult.Output != `"boom"` {
		t.Fatalf("expected failed tool result, got %+v", evs)
	}
}

func TestEventNormalizer_SessionInfoAndCustomHook(t *testing.T) {
	hookCalled := false
	norm := NewEventNormalizer(agents.BackendAgy, "inst-1", "ses-1", nil, func(ctx UpdateHookContext) ([]agents.NormalizedEvent, bool) {
		if ctx.Update.Plan != nil {
			hookCalled = true
			return []agents.NormalizedEvent{{
				InstanceID: ctx.InstanceID,
				SessionID:  ctx.SessionID,
				Backend:    ctx.Backend,
				Timestamp:  ctx.Timestamp,
				Type:       agents.EventLifecycle,
				Lifecycle:  &agents.LifecycleEvent{State: "plan_updated"},
			}}, true
		}
		return nil, false
	})

	_ = norm.NormalizeUpdate(acpsdk.SessionUpdate{
		SessionInfoUpdate: &acpsdk.SessionSessionInfoUpdate{
			Title: acpTitlePatch("Renamed Session"),
		},
	})
	if norm.LatestTitle() != "Renamed Session" {
		t.Fatalf("LatestTitle = %q, want Renamed Session", norm.LatestTitle())
	}

	evs := norm.NormalizeUpdate(acpsdk.UpdatePlan(acpsdk.PlanEntry{Content: "step 1", Status: acpsdk.PlanEntryStatusPending}))
	if !hookCalled || len(evs) != 1 || evs[0].Type != agents.EventLifecycle || evs[0].Lifecycle.State != "plan_updated" {
		t.Fatalf("expected custom hook lifecycle event, got %+v (hookCalled=%v)", evs, hookCalled)
	}
}

func acpTitlePatch(v string) acpsdk.Patch[string] {
	return acpsdk.PatchSet(v)
}

func TestReplayCollectorReconstructsTurns(t *testing.T) {
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	collector := NewReplayCollector(agents.BackendAgy, "inst-1", "ses-replay", func() time.Time { return base })

	collector.Collect(acpsdk.UpdateUserMessageText("请查 "))
	collector.Collect(acpsdk.UpdateUserMessageText("go.mod"))
	collector.Collect(acpsdk.UpdateAgentThoughtText("准备读"))
	collector.Collect(acpsdk.UpdateAgentThoughtText("取文件"))
	collector.Collect(acpsdk.UpdateAgentMessageText("我先看看"))
	collector.Collect(acpsdk.SessionUpdate{
		ToolCall: &acpsdk.SessionUpdateToolCall{
			ToolCallId: "tc-1",
			Title:      "read_file",
			RawInput:   json.RawMessage(`{"path":"go.mod"}`),
		},
	})
	collector.Collect(acpsdk.SessionUpdate{
		ToolCallUpdate: &acpsdk.SessionToolCallUpdate{
			ToolCallId: "tc-1",
			Status:     acpsdk.PatchSet(acpsdk.ToolCallStatusCompleted),
			RawOutput:  acpsdk.PatchSet(json.RawMessage(`"module devplatform"`)),
		},
	})
	collector.Collect(acpsdk.UpdateAgentMessageText("模块名是 devplatform。"))

	events := collector.Finish()
	if len(events) != 6 {
		t.Fatalf("Finish emitted %d events, want 6: %+v", len(events), events)
	}
	for i, ev := range events {
		if !ev.Replayed {
			t.Errorf("events[%d].Replayed = false, want true", i)
		}
		if i > 0 && !events[i].Timestamp.After(events[i-1].Timestamp) {
			t.Errorf("events[%d].Timestamp = %v not after previous %v", i, events[i].Timestamp, events[i-1].Timestamp)
		}
	}
	if events[0].Message.Role != "user" || events[0].Message.Text != "请查 go.mod" {
		t.Errorf("events[0] = %+v", events[0].Message)
	}
	if events[1].Thinking == nil || events[1].Thinking.Text != "准备读取文件" {
		t.Errorf("events[1] = %+v", events[1])
	}
	if events[2].Message.Role != "assistant" || events[2].Message.Text != "我先看看" {
		t.Errorf("events[2] = %+v", events[2].Message)
	}
	if events[3].ToolCall == nil || events[3].ToolCall.Name != "read_file" {
		t.Errorf("events[3] = %+v", events[3])
	}
	if events[4].ToolResult == nil || events[4].ToolResult.Output != `"module devplatform"` {
		t.Errorf("events[4] = %+v", events[4])
	}
	if events[5].Message.Role != "assistant" || events[5].Message.Text != "模块名是 devplatform。" {
		t.Errorf("events[5] = %+v", events[5].Message)
	}
}
