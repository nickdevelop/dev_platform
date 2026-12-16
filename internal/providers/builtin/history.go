package builtin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"devplatform/internal/core/agents"
)

// Compile-time proof the builtin adapter serves history reads.
var _ agents.HistoryReader = (*Adapter)(nil)

// Compile-time proof that the builtin adapter can serve lazy history images.
var _ agents.HistoryImageReader = (*Adapter)(nil)

// loadTranscriptRecords reads the stored transcript of one session. A turn
// snapshots it before recording the fresh user message, so the rebuilt context
// carries prior turns only.
func (a *Adapter) loadTranscriptRecords(ctx context.Context, sessionID string) ([]TranscriptRecord, error) {
	records, err := a.store.Load(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("builtin: load transcript: %w", err)
	}
	return records, nil
}

// renderHistoryMessages renders stored records as provider-neutral context
// messages, so a session keeps its memory across platform restarts and remains
// decoupled from specific LLM wire formats.
func renderHistoryMessages(records []TranscriptRecord, endpoint ModelEndpoint) []contextMessage {
	// If a compaction checkpoint exists, start from the latest checkpoint summary
	// and keep only records at or after KeepFromSeq.
	var prefixMessages []contextMessage
	lastCompactIdx := -1
	var latestCompact compactionRecord
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Kind == TranscriptCompaction {
			if err := json.Unmarshal(records[i].Payload, &latestCompact); err == nil && strings.TrimSpace(latestCompact.Summary) != "" {
				lastCompactIdx = i
			}
			break
		}
	}
	if lastCompactIdx >= 0 {
		prefixMessages = append(prefixMessages, textContextMessage("user", formatCompactionSummaryMessage(latestCompact)))
		trimmed := make([]TranscriptRecord, 0, len(records)-lastCompactIdx)
		for _, r := range records[lastCompactIdx+1:] {
			if r.Seq >= latestCompact.KeepFromSeq {
				trimmed = append(trimmed, r)
			}
		}
		records = trimmed
	}

	messages := make([]contextMessage, 0, len(prefixMessages)+len(records))
	messages = append(messages, prefixMessages...)
	// A call is only replayable when it carries a usable id: a model that omits
	// one leaves the record unanswerable, and an assistant tool_calls message
	// without its matching tool replies is rejected by OpenAI-compatible
	// services.
	callMeta := make(map[string]toolCallRecord)
	for _, record := range records {
		if record.Kind != TranscriptToolCall {
			continue
		}
		var payload toolCallRecord
		if err := json.Unmarshal(record.Payload, &payload); err != nil {
			continue
		}
		if payload.Name != "" && payload.CallID != "" {
			callMeta[payload.CallID] = payload
		}
	}
	emitted := make(map[string]bool, len(callMeta))
	// Tools of one step arrive as consecutive call records; they are gathered
	// into one assistant message and flushed when their replies start, so the
	// rebuilt context always pairs calls and replies.
	pending := make([]contextToolCall, 0, 2)
	flushCalls := func() {
		if len(pending) == 0 {
			return
		}
		messages = append(messages, contextMessage{Role: "assistant", ToolCalls: pending})
		pending = nil
	}
	dropCalls := func() {
		// A call the transcript never answered cannot be sent back: the tool
		// reply OpenAI expects next is missing, and inventing one would feed
		// the model a result that never happened.
		pending = nil
	}

	for _, record := range records {
		if record.Kind != TranscriptToolCall && record.Kind != TranscriptToolResult && len(pending) > 0 {
			dropCalls()
		}
		switch record.Kind {
		case TranscriptUser:
			var payload userRecord
			_ = json.Unmarshal(record.Payload, &payload)
			userText := record.Content
			if payload.ContextText != "" {
				userText = payload.ContextText
			}
			message := textContextMessage("user", userText)
			if len(payload.Images) > 0 && endpoint.SupportsImage {
				for _, image := range payload.Images {
					if image.Data == "" {
						continue
					}
					message.Images = append(message.Images, agents.ImageAttachment{
						ID:        image.ID,
						Name:      image.Name,
						MediaType: image.MediaType,
						Data:      image.Data,
					})
				}
			}
			messages = append(messages, message)
		case TranscriptThinking, TranscriptCompaction, TranscriptPlanState:
			// Internal control/reasoning records are not replayed directly as raw turns.
		case TranscriptAssistant:
			messages = append(messages, textContextMessage("assistant", record.Content))
		case TranscriptToolCall:
			var payload toolCallRecord
			if err := json.Unmarshal(record.Payload, &payload); err != nil || payload.Name == "" || payload.CallID == "" {
				continue
			}
			if _, ok := callMeta[payload.CallID]; !ok || emitted[payload.CallID] {
				// A legacy duplicate write of a call already announced.
				continue
			}
			emitted[payload.CallID] = true
			pending = append(pending, contextToolCall{
				ID:        payload.CallID,
				Name:      payload.Name,
				Arguments: string(payload.Input),
			})
		case TranscriptToolResult:
			var payload toolResultRecord
			if err := json.Unmarshal(record.Payload, &payload); err != nil {
				payload.Output = compactJSONString(record.Payload)
			}
			flushCalls()
			meta, ok := callMeta[payload.CallID]
			if !ok {
				// No call on record answers this output: sending an orphan tool
				// message would break the same protocol invariant.
				continue
			}
			messages = append(messages, contextMessage{
				Role:       "tool",
				Text:       payload.Output,
				ToolCallID: payload.CallID,
				ToolName:   meta.Name,
				ToolArgs:   string(meta.Input),
			})
		case TranscriptError:
			// A failed turn is told back so the next round knows why the
			// previous one stopped.
			note := "系统提示：上一回合执行失败"
			if record.Content != "" {
				note += "：" + strings.TrimSpace(firstLine(record.Content))
			}
			messages = append(messages, textContextMessage("user", note))
		}
	}
	flushCalls()
	return messages
}

// compactJSONString renders a payload blob as the model-facing fallback text.
func compactJSONString(raw []byte) string {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return strings.TrimSpace(string(raw))
	}
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

// ListHistory replays a stored transcript as normalized events, oldest
// first, so the workbench rebuilds a conversation whose original runtime is
// long gone. Only the events the main conversation view consumes are stored,
// which is the same set a live stream produced.
func (a *Adapter) ListHistory(ctx context.Context, request agents.ListHistoryRequest) (agents.HistoryResult, error) {
	if err := ctx.Err(); err != nil {
		return agents.HistoryResult{}, err
	}
	if err := request.Validate(); err != nil {
		return agents.HistoryResult{}, err
	}
	records, err := a.store.Load(ctx, request.SessionID)
	if err != nil {
		return agents.HistoryResult{}, err
	}
	// The request's directory is authorized by the platform; a mismatch
	// between a transcript and the requested directory is treated as not
	// found rather than a leak of another project's transcript.
	exists, err := a.store.Exists(ctx, request.SessionID)
	if err != nil {
		return agents.HistoryResult{}, err
	}
	if !exists {
		return agents.HistoryResult{Events: []agents.NormalizedEvent{}}, nil
	}
	directory, err := a.sessionDirectory(request.SessionID)
	if err == nil && directory != "" && directory != request.Directory {
		return agents.HistoryResult{}, errors.New("builtin: transcript belongs to another working directory")
	}

	events := transcriptToEvents(records)
	return agents.PageHistory(events, request.Limit, request.Before)
}

// transcriptToEvents converts stored records into replayed events. The caller
// applies the shared page bound; Sequence is renumbered there.
func transcriptToEvents(records []TranscriptRecord) []agents.NormalizedEvent {
	events := make([]agents.NormalizedEvent, 0, len(records))
	seenCalls := make(map[string]bool)
	for index, record := range records {
		timestamp := record.CreatedAt
		event := agents.NormalizedEvent{
			Backend:   agents.BackendBuiltin,
			Replayed:  true,
			Timestamp: timestamp,
		}
		switch record.Kind {
		case TranscriptUser:
			event.Type = agents.EventMessage
			event.Message = &agents.MessagePayload{Role: "user", Text: record.Content, Final: true}
			event.Message.Images = builtinHistoryImages(record)
		case TranscriptAssistant:
			event.Type = agents.EventMessage
			event.Message = &agents.MessagePayload{Role: "assistant", Text: record.Content, Final: true}
		case TranscriptThinking:
			event.Type = agents.EventThinking
			event.Thinking = &agents.ThinkingPayload{Text: record.Content, Final: true}
		case TranscriptToolCall:
			var payload toolCallRecord
			if err := json.Unmarshal(record.Payload, &payload); err != nil {
				continue
			}
			if payload.CallID != "" {
				if seenCalls[payload.CallID] {
					// Legacy transcripts recorded every call twice (the
					// handoff batch plus the per-call write); replay shows the
					// invocation once so the log does not repeat the card.
					continue
				}
				seenCalls[payload.CallID] = true
			} else if index+1 < len(records) && records[index+1].Kind == TranscriptToolCall {
				// A legacy call whose model omitted the id: the identified
				// twin written right after it is the same invocation, so the
				// anonymous copy is dropped instead of rendering a card no
				// result can ever answer.
				var next toolCallRecord
				if json.Unmarshal(records[index+1].Payload, &next) == nil && next.CallID != "" &&
					next.Name == payload.Name && string(next.Input) == string(payload.Input) {
					continue
				}
			}
			event.Type = agents.EventToolCall
			event.ToolCall = &agents.ToolCallPayload{
				CallID: payload.CallID,
				Name:   payload.Name,
				Input:  payload.Input,
			}
		case TranscriptToolResult:
			var payload toolResultRecord
			if err := json.Unmarshal(record.Payload, &payload); err != nil {
				continue
			}
			event.Type = agents.EventToolResult
			event.ToolResult = &agents.ToolResultPayload{
				CallID:  payload.CallID,
				Output:  payload.Output,
				IsError: payload.IsError,
			}
		case TranscriptError:
			event.Type = agents.EventError
			event.Error = &agents.ErrorPayload{Code: "turn_failed", Message: record.Content}
		case TranscriptCompaction, TranscriptPlanState:
			continue
		default:
			continue
		}
		event.Sequence = uint64(index + 1)
		events = append(events, event)
	}
	return agents.NewDeliveryGate().AdmitAll(events)
}

// builtinHistoryImages parses the payload of one user record. Image ids are
// <record seq>:<stored id> so they stay stable across history pages and can be
// fetched without embedding the transcript again. Oversized bodies were stored
// by identity only and are skipped: there is nothing to serve.
func builtinHistoryImages(record TranscriptRecord) []agents.ImageAttachment {
	if len(record.Payload) == 0 {
		return nil
	}
	var payload userRecord
	if err := json.Unmarshal(record.Payload, &payload); err != nil {
		return nil
	}
	images := make([]agents.ImageAttachment, 0, len(payload.Images))
	for index, image := range payload.Images {
		if image.Data == "" {
			continue
		}
		id := image.ID
		if id == "" {
			id = fmt.Sprintf("image_%d", index+1)
		}
		size := int64(base64.StdEncoding.DecodedLen(len(image.Data)))
		if decoded, decodeErr := base64.StdEncoding.DecodeString(image.Data); decodeErr == nil {
			size = int64(len(decoded))
		}
		images = append(images, agents.ImageAttachment{
			ID:        fmt.Sprintf("%d:%s", record.Seq, id),
			Name:      image.Name,
			MediaType: image.MediaType,
			Data:      image.Data,
			Size:      size,
		})
	}
	return images
}

// ReadHistoryImage serves one stored image by the id history replay emitted.
func (a *Adapter) ReadHistoryImage(ctx context.Context, request agents.HistoryImageRequest) (agents.ImageAttachment, error) {
	if err := ctx.Err(); err != nil {
		return agents.ImageAttachment{}, err
	}
	if err := request.Validate(); err != nil {
		return agents.ImageAttachment{}, err
	}
	directory, err := a.sessionDirectory(request.SessionID)
	if err == nil && directory != "" && directory != request.Directory {
		return agents.ImageAttachment{}, agents.ErrHistoryImageNotFound
	}
	records, err := a.store.Load(ctx, request.SessionID)
	if err != nil {
		return agents.ImageAttachment{}, fmt.Errorf("builtin: load history image: %w", err)
	}
	for _, record := range records {
		if record.Kind != TranscriptUser {
			continue
		}
		for _, image := range builtinHistoryImages(record) {
			if image.ID == request.ImageID {
				return image, nil
			}
		}
	}
	return agents.ImageAttachment{}, agents.ErrHistoryImageNotFound
}
