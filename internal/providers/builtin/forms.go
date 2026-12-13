package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"devplatform/internal/core/agents"
	"devplatform/internal/providers/builtin/tools"
)

// formPending tracks one active ask_user questionnaire waiting on a reply.
// The channel is buffered so ReplyForm never blocks the caller.
type formPending struct {
	info   agents.FormInfo
	answer chan map[string]any
}

// formOption mirrors the standard option schema rendered by the workbench
// (web/src/features/chat/interactions/types.ts).
type formOption struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// formField mirrors the standard field schema rendered by QuestionQueue.
type formField struct {
	Key         string       `json:"key"`
	Type        string       `json:"type"`
	Title       string       `json:"title,omitempty"`
	Description string       `json:"description,omitempty"`
	Required    bool         `json:"required,omitempty"`
	Options     []formOption `json:"options,omitempty"`
	Custom      bool         `json:"custom,omitempty"`
}

func buildAskUserForm(sessionID, formID string, questions []tools.AskUserQuestion) (agents.FormInfo, []string, error) {
	fields := make([]formField, 0, len(questions))
	keys := make([]string, 0, len(questions))
	usedKeys := make(map[string]bool, len(questions))
	title := "请补充信息"

	for idx, q := range questions {
		if idx == 0 {
			if q.Header != "" {
				title = q.Header
			} else if q.Question != "" {
				title = q.Question
			}
		}

		key := strings.TrimSpace(q.ID)
		if key == "" || usedKeys[key] {
			key = fmt.Sprintf("q%d", idx)
		}
		for usedKeys[key] {
			key = fmt.Sprintf("%s_%d", key, idx)
		}
		usedKeys[key] = true
		keys = append(keys, key)

		field := formField{
			Key:      key,
			Type:     "string",
			Title:    q.Header,
			Required: true,
		}
		if field.Title == "" {
			field.Title = q.Question
		} else {
			field.Description = q.Question
		}
		if field.Title == "" {
			field.Title = key
		}

		if len(q.Options) > 0 {
			field.Options = make([]formOption, 0, len(q.Options))
			for _, opt := range q.Options {
				field.Options = append(field.Options, formOption{
					Value:       opt.Label,
					Label:       opt.Label,
					Description: opt.Description,
				})
			}
			if q.Multiple {
				field.Type = "multiselect"
			} else {
				field.Custom = true
			}
		}

		fields = append(fields, field)
	}

	encoded, err := json.Marshal(fields)
	if err != nil {
		return agents.FormInfo{}, nil, fmt.Errorf("builtin: encode ask_user form fields: %w", err)
	}

	return agents.FormInfo{
		ID:        formID,
		SessionID: sessionID,
		Title:     title,
		Fields:    encoded,
	}, keys, nil
}

func (a *Adapter) askUserForm(
	ctx context.Context,
	inst *instance,
	ref agents.SessionRef,
	state *sessionState,
	args tools.AskUserArgs,
) (string, error) {
	formID := ""
	if id, err := a.newID(); err == nil && strings.TrimSpace(id) != "" {
		formID = id
	} else {
		formID = fmt.Sprintf("form-%d", time.Now().UnixNano())
	}

	info, keys, err := buildAskUserForm(ref.SessionID, formID, args.Questions)
	if err != nil {
		return "", err
	}

	pending := &formPending{
		info:   info,
		answer: make(chan map[string]any, 1),
	}

	a.mu.Lock()
	a.pendingForms[formID] = pending
	if state != nil {
		state.forms[formID] = pending
	}
	a.mu.Unlock()

	inst.publish(agents.NormalizedEvent{
		Type:      agents.EventInteraction,
		SessionID: ref.SessionID,
		Timestamp: a.now(),
		Interaction: &agents.InteractionPayload{
			ID:    formID,
			Kind:  agents.InteractionForm,
			Phase: agents.InteractionRequested,
			Form:  &info,
		},
	})

	defer func() {
		a.mu.Lock()
		delete(a.pendingForms, formID)
		if state != nil {
			delete(state.forms, formID)
		}
		a.mu.Unlock()
		inst.publish(agents.NormalizedEvent{
			Type:      agents.EventInteraction,
			SessionID: ref.SessionID,
			Timestamp: a.now(),
			Interaction: &agents.InteractionPayload{
				ID:    formID,
				Kind:  agents.InteractionForm,
				Phase: agents.InteractionResolved,
			},
		})
	}()

	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case rawAnswer := <-pending.answer:
		return formatAskUserAnswer(args.Questions, keys, rawAnswer), nil
	}
}

type askUserAnswerEntry struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	Answer   any    `json:"answer"`
}

func formatAskUserAnswer(questions []tools.AskUserQuestion, keys []string, rawAnswer map[string]any) string {
	entries := make([]askUserAnswerEntry, 0, len(questions))
	matchedAny := false

	for idx, q := range questions {
		key := fmt.Sprintf("q%d", idx)
		if idx < len(keys) {
			key = keys[idx]
		}
		val, ok := rawAnswer[key]
		if ok {
			matchedAny = true
		}
		entries = append(entries, askUserAnswerEntry{
			ID:       key,
			Question: q.Question,
			Answer:   val,
		})
	}

	// Automated watchers (e.g. BOT / collaborative flows) reply with {"answer": "..."}.
	if !matchedAny {
		if fallback, ok := rawAnswer["answer"]; ok {
			payload, _ := json.Marshal(map[string]any{
				"answer": fallback,
			})
			return string(payload)
		}
	}

	payload, _ := json.Marshal(map[string]any{
		"answers": entries,
	})
	return string(payload)
}
