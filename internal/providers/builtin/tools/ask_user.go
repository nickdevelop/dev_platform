package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// AskUserOption represents a selectable option in an ask_user question.
type AskUserOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// AskUserQuestion represents one question item in an ask_user questionnaire.
type AskUserQuestion struct {
	ID       string          `json:"id,omitempty"`
	Header   string          `json:"header,omitempty"`
	Question string          `json:"question"`
	Options  []AskUserOption `json:"options,omitempty"`
	Multiple bool            `json:"multiple,omitempty"`
}

// AskUserArgs holds the arguments for the ask_user tool.
type AskUserArgs struct {
	Questions []AskUserQuestion `json:"questions"`
}

// UserAsker handles interactive ask_user questionnaire requests and blocks until
// the user replies or the context is cancelled.
type UserAsker func(ctx context.Context, args AskUserArgs) (string, error)

type userAskerContextKey struct{}

// WithUserAsker attaches a UserAsker callback to ctx.
func WithUserAsker(ctx context.Context, asker UserAsker) context.Context {
	if asker == nil {
		return ctx
	}
	return context.WithValue(ctx, userAskerContextKey{}, asker)
}

// UserAskerFrom retrieves the UserAsker attached to ctx, or nil if absent.
func UserAskerFrom(ctx context.Context) UserAsker {
	if ctx == nil {
		return nil
	}
	asker, _ := ctx.Value(userAskerContextKey{}).(UserAsker)
	return asker
}

func handleAskUser(ctx context.Context, _ string, argsJSON string) (string, error) {
	var args AskUserArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("invalid ask_user arguments: %w", err)
	}

	// Filter and normalize questions; tolerate a flat single-question fallback
	// if a small model omits the questions wrapper.
	if len(args.Questions) == 0 {
		var single AskUserQuestion
		if err := json.Unmarshal([]byte(argsJSON), &single); err == nil && strings.TrimSpace(single.Question) != "" {
			args.Questions = []AskUserQuestion{single}
		}
	}

	cleaned := make([]AskUserQuestion, 0, len(args.Questions))
	for _, q := range args.Questions {
		q.ID = strings.TrimSpace(q.ID)
		q.Header = strings.TrimSpace(q.Header)
		q.Question = strings.TrimSpace(q.Question)
		if q.Question == "" {
			continue
		}
		opts := make([]AskUserOption, 0, len(q.Options))
		for _, opt := range q.Options {
			opt.Label = strings.TrimSpace(opt.Label)
			opt.Description = strings.TrimSpace(opt.Description)
			if opt.Label == "" {
				continue
			}
			opts = append(opts, opt)
		}
		q.Options = opts
		cleaned = append(cleaned, q)
	}
	if len(cleaned) == 0 {
		return "", errors.New("ask_user: at least one non-empty question is required")
	}
	args.Questions = cleaned

	asker := UserAskerFrom(ctx)
	if asker == nil {
		return "", errors.New("ask_user is unavailable in the current execution context; ask the user directly in your reply instead")
	}
	return asker(ctx, args)
}
