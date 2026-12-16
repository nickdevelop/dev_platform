package acp

import (
	"encoding/json"
	"strings"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"

	"devplatform/internal/core/agents"
)

// UpdateHookContext provides context to NormalizeUpdateHook when a provider
// customizes or extends standard ACP session update normalization.
type UpdateHookContext struct {
	Backend    agents.BackendID
	InstanceID string
	SessionID  string
	Model      string
	Timestamp  time.Time
	Update     acpsdk.SessionUpdate
	Default    []agents.NormalizedEvent
}

// NormalizeUpdateHook allows providers to override or augment the normalized
// events emitted for a single ACP SessionUpdate. Returning handled=true replaces
// the default normalized events with the returned slice.
type NormalizeUpdateHook func(ctx UpdateHookContext) (events []agents.NormalizedEvent, handled bool)

type toolCallMeta struct {
	name  string
	input json.RawMessage
}

func hasMeaningfulJSONInput(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed != "" && trimmed != "null" && trimmed != "{}"
}

// EventNormalizer translates ACP SessionUpdate notifications into platform
// NormalizedEvents admitted by agents.DeliveryGate.
type EventNormalizer struct {
	instanceID string
	sessionID  string
	backend    agents.BackendID
	model      string
	now        func() time.Time
	hook       NormalizeUpdateHook

	currentTurnID       string
	turnActive          bool
	accumulatedText     strings.Builder
	accumulatedThinking strings.Builder
	thinkingStartedAt   time.Time
	latestTitle         string
	toolCalls           map[string]toolCallMeta
	gate                *agents.DeliveryGate
}

// NewEventNormalizer creates a normalizer for one ACP session stream.
func NewEventNormalizer(backend agents.BackendID, instanceID, sessionID string, now func() time.Time, hook NormalizeUpdateHook) *EventNormalizer {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &EventNormalizer{
		instanceID: instanceID,
		sessionID:  sessionID,
		backend:    backend,
		now:        now,
		hook:       hook,
		toolCalls:  make(map[string]toolCallMeta),
		gate:       agents.NewDeliveryGate(),
	}
}

// SetSessionID updates the resolved native session ID.
func (n *EventNormalizer) SetSessionID(sessionID string) {
	n.sessionID = sessionID
}

// SetModel updates the active model identifier stamped onto assistant messages.
func (n *EventNormalizer) SetModel(model string) {
	n.model = model
}

// SessionID returns the current session ID.
func (n *EventNormalizer) SessionID() string {
	return n.sessionID
}

// LatestTitle returns the most recent session title reported via session_info_update, if any.
func (n *EventNormalizer) LatestTitle() string {
	return n.latestTitle
}

// StartTurn opens a turn with turnID and resets per-turn text buffers.
func (n *EventNormalizer) StartTurn(turnID string) {
	n.currentTurnID = turnID
	n.turnActive = true
	n.accumulatedText.Reset()
	n.accumulatedThinking.Reset()
	n.thinkingStartedAt = time.Time{}
}

// CurrentTurnID returns the active turn ID.
func (n *EventNormalizer) CurrentTurnID() string {
	return n.currentTurnID
}

func (n *EventNormalizer) messageModel() *agents.MessageModel {
	if n.model == "" {
		return nil
	}
	return &agents.MessageModel{
		ID:       n.model,
		Provider: string(n.backend),
	}
}

// NormalizeUpdate converts a typed ACP SessionUpdate into platform NormalizedEvents.
func (n *EventNormalizer) NormalizeUpdate(update acpsdk.SessionUpdate) []agents.NormalizedEvent {
	ts := n.now()
	var events []agents.NormalizedEvent

	switch {
	case update.UserMessageChunk != nil:
		// user_message_chunk is the agent's echo of the client's prompt; the
		// workbench renders user turns optimistically, so consume silently.
		events = nil

	case update.AgentMessageChunk != nil:
		text := extractContentBlockText(update.AgentMessageChunk.Content)
		if text != "" {
			events = append(events, n.flushThinking(ts)...)
			n.accumulatedText.WriteString(text)
			events = append(events, agents.NormalizedEvent{
				InstanceID: n.instanceID,
				SessionID:  n.sessionID,
				Backend:    n.backend,
				Timestamp:  ts,
				Type:       agents.EventMessage,
				Message: &agents.MessagePayload{
					Role:  "assistant",
					Text:  text,
					Final: false,
					Model: n.messageModel(),
				},
			})
		}

	case update.AgentThoughtChunk != nil:
		text := extractContentBlockText(update.AgentThoughtChunk.Content)
		if text != "" {
			if n.thinkingStartedAt.IsZero() {
				n.thinkingStartedAt = ts
			}
			n.accumulatedThinking.WriteString(text)
		}

	case update.ToolCall != nil:
		tc := update.ToolCall
		events = append(events, n.flushThinking(ts)...)
		name := ""
		if tc.Name != nil {
			name = *tc.Name
		}
		if name == "" {
			name = tc.Title
		}
		callID := string(tc.ToolCallId)
		n.toolCalls[callID] = toolCallMeta{name: name, input: tc.RawInput}
		events = append(events, agents.NormalizedEvent{
			InstanceID: n.instanceID,
			SessionID:  n.sessionID,
			Backend:    n.backend,
			Timestamp:  ts,
			Type:       agents.EventToolCall,
			ToolCall: &agents.ToolCallPayload{
				CallID: callID,
				Name:   name,
				Input:  tc.RawInput,
			},
		})

	case update.ToolCallUpdate != nil:
		tc := update.ToolCallUpdate
		callID := string(tc.ToolCallId)
		meta := n.toolCalls[callID]
		if name, ok := tc.Name.Value(); ok && name != "" {
			meta.name = name
		} else if meta.name == "" {
			if title, ok := tc.Title.Value(); ok && title != "" {
				meta.name = title
			}
		}
		if rawIn, ok := tc.RawInput.Value(); ok && hasMeaningfulJSONInput(rawIn) {
			if string(rawIn) != string(meta.input) {
				meta.input = rawIn
				events = append(events, agents.NormalizedEvent{
					InstanceID: n.instanceID,
					SessionID:  n.sessionID,
					Backend:    n.backend,
					Timestamp:  ts,
					Type:       agents.EventToolCall,
					ToolCall: &agents.ToolCallPayload{
						CallID: callID,
						Name:   meta.name,
						Input:  rawIn,
					},
				})
			}
		}
		n.toolCalls[callID] = meta

		status, ok := tc.Status.Value()
		if !ok || (status != acpsdk.ToolCallStatusCompleted && status != acpsdk.ToolCallStatusFailed) {
			break
		}
		output := extractToolUpdateOutput(tc)
		events = append(events, agents.NormalizedEvent{
			InstanceID: n.instanceID,
			SessionID:  n.sessionID,
			Backend:    n.backend,
			Timestamp:  ts,
			Type:       agents.EventToolResult,
			ToolResult: &agents.ToolResultPayload{
				CallID:  callID,
				Output:  output,
				IsError: status == acpsdk.ToolCallStatusFailed,
			},
		})

	case update.SessionInfoUpdate != nil:
		if title, ok := update.SessionInfoUpdate.Title.Value(); ok && strings.TrimSpace(title) != "" {
			n.latestTitle = strings.TrimSpace(title)
		}
	}

	if n.hook != nil {
		if custom, handled := n.hook(UpdateHookContext{
			Backend:    n.backend,
			InstanceID: n.instanceID,
			SessionID:  n.sessionID,
			Model:      n.model,
			Timestamp:  ts,
			Update:     update,
			Default:    events,
		}); handled {
			events = custom
		}
	}

	return n.gate.AdmitAll(events)
}

// EndTurn flushes any pending settled EventThinking, emits the closing EventMessage
// (Final: true) with the full accumulated snapshot, and concludes with EventTurn.
func (n *EventNormalizer) EndTurn(outcome agents.TurnOutcome, usage *acpsdk.Usage) []agents.NormalizedEvent {
	ts := n.now()
	var events []agents.NormalizedEvent
	events = append(events, n.flushThinking(ts)...)

	msgUsage := mapACPUsage(usage)

	finalText := n.accumulatedText.String()
	events = append(events, agents.NormalizedEvent{
		InstanceID: n.instanceID,
		SessionID:  n.sessionID,
		Backend:    n.backend,
		Timestamp:  ts,
		Type:       agents.EventMessage,
		Message: &agents.MessagePayload{
			Role:  "assistant",
			Text:  finalText,
			Final: true,
			Usage: msgUsage,
			Model: n.messageModel(),
		},
	})

	turnID := n.currentTurnID
	if turnID == "" {
		turnID = "turn-final"
	}
	events = append(events, agents.NormalizedEvent{
		InstanceID: n.instanceID,
		SessionID:  n.sessionID,
		Backend:    n.backend,
		Timestamp:  ts,
		Type:       agents.EventTurn,
		Turn: &agents.TurnPayload{
			ID:      turnID,
			Phase:   agents.TurnEnded,
			Outcome: outcome,
		},
	})

	n.turnActive = false
	n.accumulatedText.Reset()
	return n.gate.AdmitAll(events)
}

func (n *EventNormalizer) flushThinking(ts time.Time) []agents.NormalizedEvent {
	if n.accumulatedThinking.Len() == 0 {
		return nil
	}
	text := n.accumulatedThinking.String()
	n.accumulatedThinking.Reset()
	var durationMs int64
	if !n.thinkingStartedAt.IsZero() && !ts.Before(n.thinkingStartedAt) {
		durationMs = ts.Sub(n.thinkingStartedAt).Milliseconds()
	}
	n.thinkingStartedAt = time.Time{}
	return []agents.NormalizedEvent{{
		InstanceID: n.instanceID,
		SessionID:  n.sessionID,
		Backend:    n.backend,
		Timestamp:  ts,
		Type:       agents.EventThinking,
		Thinking: &agents.ThinkingPayload{
			Text:       text,
			Final:      true,
			DurationMs: durationMs,
		},
	}}
}

func extractContentBlockText(block acpsdk.ContentBlock) string {
	switch {
	case block.Text != nil:
		return block.Text.Text
	case block.Resource != nil && block.Resource.Resource.TextResourceContents != nil:
		return block.Resource.Resource.TextResourceContents.Text
	default:
		return ""
	}
}

func extractContentBlockImage(block acpsdk.ContentBlock) (agents.ImageAttachment, bool) {
	if block.Image == nil {
		return agents.ImageAttachment{}, false
	}
	uri := ""
	if block.Image.Uri != nil {
		uri = *block.Image.Uri
	}
	if block.Image.Data == "" && uri == "" {
		return agents.ImageAttachment{}, false
	}
	return agents.ImageAttachment{
		MediaType: block.Image.MimeType,
		Data:      block.Image.Data,
		URL:       uri,
	}, true
}

// ReplayCollector reconstructs settled chronological NormalizedEvents from
// ACP session/load replay SessionUpdate notifications.
type ReplayCollector struct {
	backend    agents.BackendID
	instanceID string
	sessionID  string
	now        func() time.Time
	baseTS     time.Time

	userText      strings.Builder
	userImages    []agents.ImageAttachment
	thinkingText  strings.Builder
	assistantText strings.Builder
	assistantImgs []agents.ImageAttachment

	toolCallIndex map[string]int
	events        []agents.NormalizedEvent
}

// NewReplayCollector constructs a collector for one session/load RPC replay.
func NewReplayCollector(backend agents.BackendID, instanceID, sessionID string, now func() time.Time) *ReplayCollector {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &ReplayCollector{
		backend:       backend,
		instanceID:    instanceID,
		sessionID:     sessionID,
		now:           now,
		baseTS:        now(),
		toolCallIndex: make(map[string]int),
	}
}

func (c *ReplayCollector) nextTS() time.Time {
	return c.baseTS.Add(time.Duration(len(c.events)) * time.Millisecond)
}

func (c *ReplayCollector) flushUser() {
	if c.userText.Len() == 0 && len(c.userImages) == 0 {
		return
	}
	text := c.userText.String()
	imgs := c.userImages
	c.userText.Reset()
	c.userImages = nil
	c.events = append(c.events, agents.NormalizedEvent{
		InstanceID: c.instanceID,
		SessionID:  c.sessionID,
		Backend:    c.backend,
		Replayed:   true,
		Timestamp:  c.nextTS(),
		Type:       agents.EventMessage,
		Message: &agents.MessagePayload{
			Role:   "user",
			Text:   text,
			Images: imgs,
			Final:  true,
		},
	})
}

func (c *ReplayCollector) flushThinking() {
	if c.thinkingText.Len() == 0 {
		return
	}
	text := c.thinkingText.String()
	c.thinkingText.Reset()
	c.events = append(c.events, agents.NormalizedEvent{
		InstanceID: c.instanceID,
		SessionID:  c.sessionID,
		Backend:    c.backend,
		Replayed:   true,
		Timestamp:  c.nextTS(),
		Type:       agents.EventThinking,
		Thinking: &agents.ThinkingPayload{
			Text:  text,
			Final: true,
		},
	})
}

func (c *ReplayCollector) flushAssistant() {
	if c.assistantText.Len() == 0 && len(c.assistantImgs) == 0 {
		return
	}
	text := c.assistantText.String()
	imgs := c.assistantImgs
	c.assistantText.Reset()
	c.assistantImgs = nil
	c.events = append(c.events, agents.NormalizedEvent{
		InstanceID: c.instanceID,
		SessionID:  c.sessionID,
		Backend:    c.backend,
		Replayed:   true,
		Timestamp:  c.nextTS(),
		Type:       agents.EventMessage,
		Message: &agents.MessagePayload{
			Role:   "assistant",
			Text:   text,
			Images: imgs,
			Final:  true,
		},
	})
}

// Collect ingests a single replayed ACP SessionUpdate notification.
func (c *ReplayCollector) Collect(update acpsdk.SessionUpdate) {
	switch {
	case update.UserMessageChunk != nil:
		c.flushThinking()
		c.flushAssistant()
		if txt := extractContentBlockText(update.UserMessageChunk.Content); txt != "" {
			c.userText.WriteString(txt)
		}
		if img, ok := extractContentBlockImage(update.UserMessageChunk.Content); ok {
			c.userImages = append(c.userImages, img)
		}

	case update.AgentThoughtChunk != nil:
		c.flushUser()
		c.flushAssistant()
		if txt := extractContentBlockText(update.AgentThoughtChunk.Content); txt != "" {
			c.thinkingText.WriteString(txt)
		}

	case update.AgentMessageChunk != nil:
		c.flushUser()
		c.flushThinking()
		if txt := extractContentBlockText(update.AgentMessageChunk.Content); txt != "" {
			c.assistantText.WriteString(txt)
		}
		if img, ok := extractContentBlockImage(update.AgentMessageChunk.Content); ok {
			c.assistantImgs = append(c.assistantImgs, img)
		}

	case update.ToolCall != nil:
		c.flushUser()
		c.flushThinking()
		c.flushAssistant()
		tc := update.ToolCall
		name := ""
		if tc.Name != nil {
			name = *tc.Name
		}
		if name == "" {
			name = tc.Title
		}
		callID := string(tc.ToolCallId)
		c.toolCallIndex[callID] = len(c.events)
		c.events = append(c.events, agents.NormalizedEvent{
			InstanceID: c.instanceID,
			SessionID:  c.sessionID,
			Backend:    c.backend,
			Replayed:   true,
			Timestamp:  c.nextTS(),
			Type:       agents.EventToolCall,
			ToolCall: &agents.ToolCallPayload{
				CallID: callID,
				Name:   name,
				Input:  tc.RawInput,
			},
		})

	case update.ToolCallUpdate != nil:
		tc := update.ToolCallUpdate
		callID := string(tc.ToolCallId)
		if idx, found := c.toolCallIndex[callID]; found && c.events[idx].ToolCall != nil {
			if rawIn, ok := tc.RawInput.Value(); ok && hasMeaningfulJSONInput(rawIn) {
				c.events[idx].ToolCall.Input = rawIn
			}
			if name, ok := tc.Name.Value(); ok && name != "" && c.events[idx].ToolCall.Name == "" {
				c.events[idx].ToolCall.Name = name
			}
		}
		status, ok := tc.Status.Value()
		if !ok || (status != acpsdk.ToolCallStatusCompleted && status != acpsdk.ToolCallStatusFailed) {
			return
		}
		c.flushUser()
		c.flushThinking()
		c.flushAssistant()
		c.events = append(c.events, agents.NormalizedEvent{
			InstanceID: c.instanceID,
			SessionID:  c.sessionID,
			Backend:    c.backend,
			Replayed:   true,
			Timestamp:  c.nextTS(),
			Type:       agents.EventToolResult,
			ToolResult: &agents.ToolResultPayload{
				CallID:  string(tc.ToolCallId),
				Output:  extractToolUpdateOutput(tc),
				IsError: status == acpsdk.ToolCallStatusFailed,
			},
		})
	}
}

// Finish flushes trailing open blocks and returns all settled replayed events.
func (c *ReplayCollector) Finish() []agents.NormalizedEvent {
	c.flushUser()
	c.flushThinking()
	c.flushAssistant()
	return agents.NewDeliveryGate().AdmitAll(c.events)
}

func extractToolUpdateOutput(tc *acpsdk.SessionToolCallUpdate) string {
	var output string
	if rawOut, ok := tc.RawOutput.Value(); ok && len(rawOut) > 0 {
		output = string(rawOut)
	}
	if output == "" || output == "{}" {
		if contents, ok := tc.Content.Value(); ok && len(contents) > 0 {
			if b, err := json.Marshal(contents); err == nil {
				output = string(b)
			}
		}
	}
	return output
}

func mapACPUsage(usage *acpsdk.Usage) *agents.MessageUsage {
	if usage == nil {
		return nil
	}
	mu := &agents.MessageUsage{
		Input:  int(usage.InputTokens),
		Output: int(usage.OutputTokens),
	}
	if usage.ThoughtTokens != nil {
		mu.Reasoning = int(*usage.ThoughtTokens)
	}
	if usage.CachedReadTokens != nil {
		mu.CacheRead = int(*usage.CachedReadTokens)
	}
	if usage.CachedWriteTokens != nil {
		mu.CacheWrite = int(*usage.CachedWriteTokens)
	}
	return mu
}
