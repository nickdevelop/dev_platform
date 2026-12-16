package sessions

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"devplatform/internal/app/instances"
	"devplatform/internal/core/agents"
)

// Service errors for the approval and form replies. A reply that arrives
// after the request is gone (answered, cancelled or timed out server-side)
// is an expired reply (HTTP 409), never a generic backend failure (HTTP 502),
// so the workbench can drop the stale control with a clear message.
var (
	// ErrPermissionExpired reports a permission reply for a request the
	// server no longer holds.
	ErrPermissionExpired = errors.New("sessions: permission request expired")
	// ErrFormExpired reports a form reply for a form the server no longer
	// holds.
	ErrFormExpired = errors.New("sessions: form expired")
)

// PermissionRequest is the JSON-stable DTO for a pending tool approval. It
// aliases the agents contract type so the session layer and the adapters
// share one declaration.
type PermissionRequest = agents.PermissionRequest

// FormInfo is the JSON-stable DTO for a pending form. Fields stays opaque
// JSON the workbench renders generically.
type FormInfo = agents.FormInfo

// nativeRef loads the session row, enforces project scope and builds the
// native ref for adapter calls. Backend-specific gating happens in the callers
// through declared capabilities or optional extensions, never by backend id.
func (s *Service) nativeRef(projectID uint, sessionID string) (agents.SessionRef, instances.Instance, error) {
	row, err := s.loadScoped(projectID, sessionID)
	if err != nil {
		return agents.SessionRef{}, instances.Instance{}, err
	}
	inst, err := s.scopedInstance(projectID, row.InstanceID)
	if err != nil {
		return agents.SessionRef{}, instances.Instance{}, err
	}
	if !instanceRunnable(inst) {
		return agents.SessionRef{}, instances.Instance{}, fmt.Errorf("%w: %s is %s", instances.ErrInstanceNotRunning, inst.ID, inst.Status)
	}
	return agents.SessionRef{
		InstanceID: row.InstanceID,
		Backend:    agents.BackendID(row.Backend),
		SessionID:  row.NativeSessionID,
		Title:      row.Title,
	}, inst, nil
}

// replierFor returns the backend's permission and form extension. A backend
// that does not implement it reports ErrUnsupportedCapability for what was
// asked, which is the same answer as a backend that declares no capability.
func (s *Service) replierFor(backend agents.BackendID, operation string) (agents.PermissionReplier, error) {
	adapter, err := s.adapter(backend)
	if err != nil {
		return nil, err
	}
	replier, ok := adapter.(agents.PermissionReplier)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedCapability, operation)
	}
	return replier, nil
}

// ListPermissionRequests returns the session's pending permission requests.
func (s *Service) ListPermissionRequests(ctx context.Context, projectID uint, sessionID string) ([]PermissionRequest, error) {
	ref, _, err := s.nativeRef(projectID, sessionID)
	if err != nil {
		return nil, err
	}
	if !s.capabilities(ref.Backend).ToolConfirmation {
		return nil, fmt.Errorf("%w: tool confirmation", ErrUnsupportedCapability)
	}
	replier, err := s.replierFor(ref.Backend, "tool confirmation")
	if err != nil {
		return nil, err
	}
	requests, err := replier.ListPermissions(ctx, ref)
	if err != nil {
		return nil, fmt.Errorf("%w: list permissions: %w", ErrBackendFailed, err)
	}
	if requests == nil {
		requests = []PermissionRequest{}
	}
	return requests, nil
}

// ReplyPermissionRequest answers a pending permission request.
func (s *Service) ReplyPermissionRequest(ctx context.Context, projectID uint, sessionID, requestID, decision, message string) error {
	ref, _, err := s.nativeRef(projectID, sessionID)
	if err != nil {
		return err
	}
	if !s.capabilities(ref.Backend).ToolConfirmation {
		return fmt.Errorf("%w: tool confirmation", ErrUnsupportedCapability)
	}
	switch decision {
	case "once", "always", "reject":
	default:
		return fmt.Errorf("%w: decision must be once, always or reject", ErrInvalidRequest)
	}
	if requestID == "" {
		return fmt.Errorf("%w: permission request id is required", ErrInvalidRequest)
	}
	replier, err := s.replierFor(ref.Backend, "tool confirmation")
	if err != nil {
		return err
	}
	if err := replier.ReplyPermission(ctx, ref, requestID, decision, message); err != nil {
		if errors.Is(err, agents.ErrReplyExpired) {
			return fmt.Errorf("%w: permission request %q is gone: %w", ErrPermissionExpired, requestID, err)
		}
		return fmt.Errorf("%w: reply permission: %w", ErrBackendFailed, err)
	}
	return nil
}

// ListForms returns the session's pending forms.
func (s *Service) ListForms(ctx context.Context, projectID uint, sessionID string) ([]FormInfo, error) {
	ref, _, err := s.nativeRef(projectID, sessionID)
	if err != nil {
		return nil, err
	}
	replier, err := s.replierFor(ref.Backend, "forms")
	if err != nil {
		return nil, err
	}
	forms, err := replier.ListForms(ctx, ref)
	if err != nil {
		return nil, fmt.Errorf("%w: list forms: %w", ErrBackendFailed, err)
	}
	if forms == nil {
		forms = []FormInfo{}
	}
	return forms, nil
}

// ReplyForm submits an answer or action (accept/decline/cancel) to a pending form.
func (s *Service) ReplyForm(ctx context.Context, projectID uint, sessionID, formID string, answer map[string]any, action string) error {
	ref, _, err := s.nativeRef(projectID, sessionID)
	if err != nil {
		return err
	}
	normalizedAction := strings.ToLower(strings.TrimSpace(action))
	if normalizedAction == "" {
		normalizedAction = agents.FormActionAccept
	}
	switch normalizedAction {
	case agents.FormActionAccept, agents.FormActionDecline, agents.FormActionCancel:
	default:
		return fmt.Errorf("%w: invalid form action %q", ErrInvalidRequest, action)
	}
	if formID == "" || (normalizedAction == agents.FormActionAccept && len(answer) == 0) {
		return fmt.Errorf("%w: form id and answer are required", ErrInvalidRequest)
	}
	replier, err := s.replierFor(ref.Backend, "forms")
	if err != nil {
		return err
	}
	if err := replier.ReplyForm(ctx, ref, formID, answer, normalizedAction); err != nil {
		if errors.Is(err, agents.ErrReplyExpired) {
			return fmt.Errorf("%w: form %q is gone: %w", ErrFormExpired, formID, err)
		}
		return fmt.Errorf("%w: reply form: %w", ErrBackendFailed, err)
	}
	return nil
}

// interactionSnapshot is the payload of the "interactions" SSE frame: the
// session's pending confirmations and forms at the moment a stream starts. The
// client replaces its pending set with it, so an interaction that settled while
// the client was away cannot linger as a stale card.
type interactionSnapshot struct {
	Permissions []PermissionRequest `json:"permissions"`
	Forms       []FormInfo          `json:"forms"`
}
