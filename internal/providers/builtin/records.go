package builtin

import (
	"encoding/json"
	"time"

	"devplatform/internal/core/agents"
)

// The record builders turn runtime facts into stored transcript rows. Payload
// JSON keeps the full, unpruned data the LLM context needs; Content carries
// optional display text and stays empty for tool results.

// buildUserRecord stores one user message with its images (identity and the
// base64 body, bounded per image, so a rebuilt history keeps the attachments).
func buildUserRecord(seq int, message agents.SendMessageRequest, now time.Time) TranscriptRecord {
	return buildUserRecordWithContext(seq, message, "", now)
}

// buildUserRecordWithContext stores one user message while preserving raw
// message.Text in Content and optional model-facing contextText in Payload.
func buildUserRecordWithContext(seq int, message agents.SendMessageRequest, contextText string, now time.Time) TranscriptRecord {
	payload := userRecord{}
	if contextText != "" && contextText != message.Text {
		payload.ContextText = contextText
	}
	for _, image := range message.Images {
		stored := agentsImage{ID: image.ID, Name: image.Name, MediaType: image.MediaType}
		if len(image.Data) <= maxStoredImageBytes {
			stored.Data = image.Data
		}
		payload.Images = append(payload.Images, stored)
	}
	encoded, _ := json.Marshal(payload)
	return TranscriptRecord{
		Seq:       seq,
		Kind:      TranscriptUser,
		Content:   message.Text,
		Payload:   encoded,
		CreatedAt: now,
	}
}

// buildAssistantNoteRecords stores the text the assistant wrote before asking
// for its tools. The calls themselves are recorded by executeToolCall, their
// single write point: recording them here as well duplicated every invocation
// in the transcript, so replay read call, call, call, result and the rebuilt
// model context carried the same call twice.
func buildAssistantNoteRecords(seq int, result *assistantResult, now time.Time) []TranscriptRecord {
	if result.Text == "" {
		return nil
	}
	return []TranscriptRecord{{
		Seq:       seq,
		Kind:      TranscriptAssistant,
		Content:   result.Text,
		CreatedAt: now,
	}}
}

// buildToolCallRecord stores one tool invocation with its full arguments. A
// malformed model fragment has no replayable JSON form, so it is stored as an
// empty object: the call keeps its id and the matching tool result stays
// addressable when the transcript is rebuilt.
func buildToolCallRecord(seq int, toolName, callID string, input json.RawMessage, now time.Time) TranscriptRecord {
	return buildToolCallRecordWithApproval(seq, toolName, callID, input, requiresApproval(toolName, nil), now)
}

func buildToolCallRecordWithApproval(seq int, toolName, callID string, input json.RawMessage, needsApproval bool, now time.Time) TranscriptRecord {
	if !json.Valid(input) {
		input = json.RawMessage("{}")
	}
	encoded, _ := json.Marshal(toolCallRecord{
		CallID:        callID,
		Name:          toolName,
		Input:         input,
		NeedsApproval: needsApproval,
	})
	return TranscriptRecord{
		Seq:       seq,
		Kind:      TranscriptToolCall,
		Payload:   encoded,
		CreatedAt: now,
	}
}

// buildToolResultRecord stores one tool outcome: the model-facing output in
// the payload. Tool results leave Content empty; history replays Payload.Output.
func buildToolResultRecord(seq int, callID, output string, isErr bool, now time.Time) TranscriptRecord {
	encoded, _ := json.Marshal(toolResultRecord{
		CallID:  callID,
		Output:  output,
		IsError: isErr,
	})
	return TranscriptRecord{
		Seq:       seq,
		Kind:      TranscriptToolResult,
		Payload:   encoded,
		CreatedAt: now,
	}
}

// buildAssistantRecords stores the final reasoning and the final assistant
// text of one completion call.
func buildAssistantRecords(seq int, result *assistantResult, now time.Time) []TranscriptRecord {
	records := make([]TranscriptRecord, 0, 2)
	if result.Reasoning != "" {
		records = append(records, TranscriptRecord{
			Seq:       seq,
			Kind:      TranscriptThinking,
			Content:   result.Reasoning,
			CreatedAt: now,
		})
		seq++
	}
	if result.Text != "" {
		records = append(records, TranscriptRecord{
			Seq:       seq,
			Kind:      TranscriptAssistant,
			Content:   result.Text,
			CreatedAt: now,
		})
	}
	return records
}

// buildErrorRecord stores one turn error for replay and context.
func buildErrorRecord(seq int, code, message string, now time.Time) TranscriptRecord {
	return TranscriptRecord{
		Seq:       seq,
		Kind:      TranscriptError,
		Content:   message,
		CreatedAt: now,
	}
}

// userContextMessage renders the stored user message into a provider-neutral
// contextMessage (plain text, or carrying image attachments when supported).
func userContextMessage(message agents.SendMessageRequest, endpoint ModelEndpoint) contextMessage {
	msg := contextMessage{Role: "user", Text: message.Text}
	if len(message.Images) > 0 && endpoint.SupportsImage {
		msg.Images = append([]agents.ImageAttachment(nil), message.Images...)
	}
	return msg
}
