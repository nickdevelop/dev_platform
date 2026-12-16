package sessions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"devplatform/internal/app/database"
	"devplatform/internal/app/instances"
	"devplatform/internal/core/agents"
	"devplatform/internal/core/textutil"
)

// History is the JSON-stable API representation of a session's replayed
// prior turns. Events carry the same envelope as the live stream, stamped with
// the session's instance and native id, and Truncated reports that older
// events exist beyond the backend's read bound.
type History struct {
	Events     []agents.NormalizedEvent `json:"events"`
	Truncated  bool                     `json:"truncated"`
	HasMore    bool                     `json:"hasMore"`
	NextCursor string                   `json:"nextCursor,omitempty"`
}

// HistoryOptions selects one history page. The zero value keeps the legacy
// behavior: the most recent MaxHistoryEvents events, inline images included.
type HistoryOptions struct {
	// Limit requests a page aligned to a user turn boundary. Zero means the
	// legacy full read (bounded by agents.MaxHistoryEvents).
	Limit int
	// Before is the opaque cursor returned by the previous page.
	Before string
	// IncludeImages keeps base64 image bodies inline. When false, adapters
	// that support lazy reads return a URL instead (used by the workbench).
	IncludeImages bool
}

// History reads a session's agent-native prior turns. History lives in the
// agent's own storage: the platform reads it on demand and keeps no copy, so
// this works for a session whose instance is no longer running.
func (s *Service) History(ctx context.Context, projectID uint, sessionID string) (History, error) {
	return s.HistoryPage(ctx, projectID, sessionID, HistoryOptions{IncludeImages: true})
}

// HistoryPage reads one page of a session's agent-native prior turns. History
// lives in the agent's own storage: the platform reads it on demand and keeps
// no copy, so this works for a session whose instance is no longer running.
func (s *Service) HistoryPage(ctx context.Context, projectID uint, sessionID string, options HistoryOptions) (History, error) {
	if options.Limit < 0 || (options.Before != "" && options.Limit == 0) {
		return History{}, fmt.Errorf("%w: invalid history page", ErrInvalidRequest)
	}
	if options.Limit > agents.MaxHistoryPageSize {
		options.Limit = agents.MaxHistoryPageSize
	}
	row, err := s.loadScoped(projectID, sessionID)
	if err != nil {
		return History{}, err
	}
	if isCollabRow(row) {
		return History{Events: []agents.NormalizedEvent{}}, nil
	}
	backend := agents.BackendID(row.Backend)
	adapter, _ := s.adapter(backend)

	// 1. DB-first: when persisted events exist, serve directly from platform DB
	// so history stays readable even when the agent binary/process is offline.
	if s.historyStore != nil {
		count, err := s.historyStore.CountMessages(row.ID)
		if err != nil {
			return History{}, err
		}
		if count > 0 {
			rows, err := s.historyStore.ListMessages(row.ID)
			if err != nil {
				return History{}, err
			}
			events, err := s.unmarshalHistoryRows(row, rows)
			if err != nil {
				return History{}, err
			}
			return s.buildHistoryPageResponse(projectID, row, events, options, adapter, false)
		}
	}

	// 2. DB has no messages yet -> one-time initialization from backend.
	if strings.HasPrefix(row.NativeSessionID, "pending-") {
		return History{Events: []agents.NormalizedEvent{}}, nil
	}
	result, err := s.fetchBackendHistory(ctx, projectID, &row, agents.ListHistoryRequest{
		SessionID: row.NativeSessionID,
	})
	if err != nil {
		return History{}, err
	}
	events, err := s.normalizeBackendHistory(row, result.Events)
	if err != nil {
		return History{}, err
	}
	if s.historyStore != nil && len(events) > 0 {
		msgRows, err := s.marshalHistoryEvents(row.ID, events)
		if err != nil {
			return History{}, err
		}
		if len(msgRows) > 0 {
			if err := s.historyStore.AppendMessages(row.ID, msgRows); err != nil {
				return History{}, err
			}
		}
		if savedRows, err := s.historyStore.ListMessages(row.ID); err == nil && len(savedRows) > 0 {
			if reloaded, err := s.unmarshalHistoryRows(row, savedRows); err == nil {
				events = reloaded
			}
		}
	}

	// Reading history is viewing, not interacting: opening a session must not
	// bump updated_at — the column the session list sorts by — no matter what
	// timestamps the backend's transcript carries. Only real activity moves it:
	// a send, a live event on the instance stream, a turn boundary or an
	// explicit turn-end callback. Without this rule a replayed transcript whose
	// last event is stamped at read time (an adapter falling back to time.Now)
	// would lift every visited session to the top of the list.
	return s.buildHistoryPageResponse(projectID, row, events, options, adapter, result.Truncated)
}

// ReloadHistory explicitly queries the backing agent for the session's current
// transcript, incrementally reconciles it into the platform database (via
// ordered semantic prefix matching), and returns the refreshed latest page.
// If the backend fails, existing database history is left untouched.
func (s *Service) ReloadHistory(ctx context.Context, projectID uint, sessionID string) (History, error) {
	row, err := s.loadScoped(projectID, sessionID)
	if err != nil {
		return History{}, err
	}
	if isCollabRow(row) {
		return History{Events: []agents.NormalizedEvent{}}, nil
	}
	if strings.HasPrefix(row.NativeSessionID, "pending-") {
		return History{Events: []agents.NormalizedEvent{}}, nil
	}
	result, err := s.fetchBackendHistory(ctx, projectID, &row, agents.ListHistoryRequest{
		SessionID: row.NativeSessionID,
	})
	if err != nil {
		return History{}, err
	}
	incoming, err := s.normalizeBackendHistory(row, result.Events)
	if err != nil {
		return History{}, err
	}

	if s.historyStore != nil {
		existingRows, err := s.historyStore.ListMessages(row.ID)
		if err != nil {
			return History{}, err
		}
		existing, err := s.unmarshalHistoryRows(row, existingRows)
		if err != nil {
			return History{}, err
		}
		appendOnly, replaceAll, replace := computeReloadDelta(existing, incoming)
		if replace {
			rows, err := s.marshalHistoryEvents(row.ID, replaceAll)
			if err != nil {
				return History{}, err
			}
			if err := s.historyStore.ReplaceMessages(row.ID, rows); err != nil {
				return History{}, err
			}
		} else if len(appendOnly) > 0 {
			rows, err := s.marshalHistoryEvents(row.ID, appendOnly)
			if err != nil {
				return History{}, err
			}
			if err := s.historyStore.AppendMessages(row.ID, rows); err != nil {
				return History{}, err
			}
		}
		if updatedRows, err := s.historyStore.ListMessages(row.ID); err == nil {
			if reloaded, err := s.unmarshalHistoryRows(row, updatedRows); err == nil {
				incoming = reloaded
			}
		}
	}

	backend := agents.BackendID(row.Backend)
	adapter, _ := s.adapter(backend)
	return s.buildHistoryPageResponse(projectID, row, incoming, HistoryOptions{
		Limit:         200,
		IncludeImages: false,
	}, adapter, result.Truncated)
}

func (s *Service) fetchBackendHistory(ctx context.Context, projectID uint, row *database.AgentSession, req agents.ListHistoryRequest) (agents.HistoryResult, error) {
	backend := agents.BackendID(row.Backend)
	if !s.capabilities(backend).SessionHistory {
		return agents.HistoryResult{}, fmt.Errorf("%w: session history", ErrUnsupportedCapability)
	}
	adapter, err := s.adapter(backend)
	if err != nil {
		return agents.HistoryResult{}, err
	}
	reader, ok := adapter.(agents.HistoryReader)
	if !ok {
		// A backend that declares the capability but cannot serve it is a
		// platform misconfiguration, not a client error; it still must not
		// present as an empty history.
		return agents.HistoryResult{}, fmt.Errorf("%w: session history", ErrUnsupportedCapability)
	}
	// Instance rows are never deleted, so a stopped or failed instance still
	// carries the working directory the transcript is keyed under.
	inst, err := s.instances.Get(row.InstanceID)
	if err != nil {
		return agents.HistoryResult{}, err
	}
	req.Directory = inst.Directory
	if req.SessionID == "" {
		req.SessionID = row.NativeSessionID
	}

	result, err := reader.ListHistory(ctx, req)
	if err != nil {
		// A stale cursor is a client/transcript problem, not an instance
		// problem; rebinding would only repeat the same read.
		if errors.Is(err, agents.ErrInvalidHistoryCursor) {
			return agents.HistoryResult{}, err
		}
		if newInst, startErr := s.instanceForBackend(ctx, projectID, row.WorktreeID, backend); startErr == nil && newInst.ID != inst.ID {
			inst = newInst
			row.InstanceID = inst.ID
			_ = s.store.UpdateInstanceID(row.ID, inst.ID)
			req.Directory = inst.Directory
			result, err = reader.ListHistory(ctx, req)
		}
	}
	if err != nil {
		if errors.Is(err, agents.ErrInvalidHistoryCursor) {
			return agents.HistoryResult{}, err
		}
		return agents.HistoryResult{}, fmt.Errorf("%w: read session history: %w", ErrBackendFailed, err)
	}
	return result, nil
}

func (s *Service) normalizeBackendHistory(row database.AgentSession, rawEvents []agents.NormalizedEvent) ([]agents.NormalizedEvent, error) {
	backend := agents.BackendID(row.Backend)
	events := make([]agents.NormalizedEvent, 0, len(rawEvents))
	for _, event := range rawEvents {
		event.InstanceID = row.InstanceID
		event.SessionID = row.NativeSessionID
		event.Backend = backend
		if err := event.Validate(); err != nil {
			return nil, fmt.Errorf("%w: invalid replayed event: %w", ErrBackendFailed, err)
		}
		events = append(events, event)
	}
	return events, nil
}

func (s *Service) buildHistoryPageResponse(projectID uint, row database.AgentSession, events []agents.NormalizedEvent, options HistoryOptions, adapter agents.AgentAdapter, backendTruncated bool) (History, error) {
	paged, err := agents.PageHistory(events, options.Limit, options.Before)
	if err != nil {
		return History{}, err
	}
	if options.IncludeImages {
		s.hydrateInlineHistoryImages(row.ID, paged.Events)
	} else {
		s.prepareLazyHistoryImages(projectID, row.ID, paged.Events, adapter)
	}
	return History{
		Events:     paged.Events,
		Truncated:  paged.Truncated || backendTruncated,
		HasMore:    paged.HasMore,
		NextCursor: paged.NextCursor,
	}, nil
}

// maxHistoryImageBytes bounds one decoded history image. The platform's
// composer accepts up to 5 MiB per image, so 10 MiB leaves room for a larger
// attachment stored by the agent without letting one request exhaust memory.
const maxHistoryImageBytes = 10 << 20

// HistoryImage reads one image from a session's agent-native transcript, for
// the lazy URL HistoryPage emits when includeImages=false. The image id is
// opaque and adapter-owned; the platform only scopes the read to the project
// and session before handing it to the adapter.
func (s *Service) HistoryImage(ctx context.Context, projectID uint, sessionID, imageID string) (agents.ImageAttachment, error) {
	if imageID == "" || len(imageID) > 128 {
		return agents.ImageAttachment{}, agents.ErrHistoryImageNotFound
	}
	row, err := s.loadScoped(projectID, sessionID)
	if err != nil {
		return agents.ImageAttachment{}, err
	}
	if isCollabRow(row) {
		return agents.ImageAttachment{}, fmt.Errorf("%w: collaborative session", ErrUnsupportedCapability)
	}
	if img, ok := s.readLocalHistoryImage(row.ID, imageID); ok && img.Data != "" {
		return img, nil
	}
	backend := agents.BackendID(row.Backend)
	if !s.capabilities(backend).SessionHistory {
		return agents.ImageAttachment{}, fmt.Errorf("%w: session history", ErrUnsupportedCapability)
	}
	adapter, err := s.adapter(backend)
	if err != nil {
		return agents.ImageAttachment{}, err
	}
	reader, ok := adapter.(agents.HistoryImageReader)
	if !ok {
		return agents.ImageAttachment{}, fmt.Errorf("%w: history images", ErrUnsupportedCapability)
	}
	inst, err := s.instances.Get(row.InstanceID)
	if err != nil {
		return agents.ImageAttachment{}, err
	}
	image, err := reader.ReadHistoryImage(ctx, agents.HistoryImageRequest{
		Directory: inst.Directory,
		SessionID: row.NativeSessionID,
		ImageID:   imageID,
	})
	if err != nil {
		if errors.Is(err, agents.ErrHistoryImageNotFound) {
			return agents.ImageAttachment{}, err
		}
		return agents.ImageAttachment{}, fmt.Errorf("%w: read history image: %w", ErrBackendFailed, err)
	}
	if image.Data == "" {
		return agents.ImageAttachment{}, agents.ErrHistoryImageNotFound
	}
	return image, nil
}

// TouchInteraction updates a native session's last interaction time to at.
func (s *Service) TouchInteraction(backend agents.BackendID, nativeSessionID string, at time.Time) {
	if at.IsZero() {
		at = s.now()
	}
	row, err := s.store.GetByNative(0, string(backend), nativeSessionID)
	if err != nil {
		return
	}
	_ = s.store.TouchUpdatedAt(row.ID, at)
}

// SendOptions carries per-turn options when sending a message to a session.
type SendOptions struct {
	Text          string
	Model         string
	ExecutionMode string
	Images        []agents.ImageAttachment
}

func (s *Service) validateExecutionMode(backend agents.BackendID, raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return "", nil
	}
	if mode != "build" && mode != "plan" {
		return "", fmt.Errorf("%w: invalid executionMode %q", ErrInvalidRequest, raw)
	}
	if !s.capabilities(backend).PlanMode {
		return "", fmt.Errorf("%w: plan mode", ErrUnsupportedCapability)
	}
	return mode, nil
}

func (s *Service) Send(ctx context.Context, projectID uint, sessionID, text, model string, images ...[]agents.ImageAttachment) (Session, error) {
	var attachedImages []agents.ImageAttachment
	if len(images) > 0 {
		attachedImages = images[0]
	}
	return s.SendWithOptions(ctx, projectID, sessionID, SendOptions{
		Text:   text,
		Model:  model,
		Images: attachedImages,
	})
}

// SendWithOptions delivers one user turn to a session with optional model and executionMode overrides.
func (s *Service) SendWithOptions(ctx context.Context, projectID uint, sessionID string, opts SendOptions) (Session, error) {
	text := opts.Text
	model := opts.Model
	attachedImages := opts.Images
	row, err := s.loadScoped(projectID, sessionID)
	if err != nil {
		return Session{}, err
	}
	if isCollabRow(row) {
		return Session{}, fmt.Errorf("%w: collaborative session", ErrUnsupportedCapability)
	}
	row = s.reconcile(row)
	if s.agentDisabled(agents.BackendID(row.Backend)) {
		return Session{}, fmt.Errorf("%w: %q", ErrAgentDisabled, row.Backend)
	}
	if strings.TrimSpace(text) == "" && len(attachedImages) == 0 {
		return Session{}, fmt.Errorf("%w: message text or images required", ErrInvalidRequest)
	}
	inst, err := s.scopedInstance(projectID, row.InstanceID)
	if err != nil {
		return Session{}, err
	}
	if !instanceRunnable(inst) {
		return Session{}, fmt.Errorf("%w: %s is %s", instances.ErrInstanceNotRunning, inst.ID, inst.Status)
	}
	if model != "" && !s.capabilities(inst.Backend).ModelSelection {
		return Session{}, fmt.Errorf("%w: model selection", ErrUnsupportedCapability)
	}
	execMode, err := s.validateExecutionMode(inst.Backend, opts.ExecutionMode)
	if err != nil {
		return Session{}, err
	}
	if execMode == "" {
		execMode = row.ExecutionMode
	}
	adapter, err := s.adapter(inst.Backend)
	if err != nil {
		return Session{}, err
	}
	// Backends do not name new sessions themselves (pi only records a name
	// when one is given), so the first message becomes the title while it
	// travels down: the adapter carries it to the backend for persistence.
	if row.Title == "" {
		if strings.TrimSpace(text) != "" {
			row.Title = textutil.DeriveSessionTitle(text)
		} else if len(attachedImages) > 0 {
			row.Title = "图片分析"
		}
	}
	ref := agents.SessionRef{
		InstanceID: row.InstanceID,
		Backend:    agents.BackendID(row.Backend),
		SessionID:  row.NativeSessionID,
		Title:      row.Title,
	}
	onBound := func(nativeSessionID string) error {
		if nativeSessionID == row.NativeSessionID {
			return nil
		}
		if err := s.bindNativeSession(row.ID, nativeSessionID); err != nil {
			return err
		}
		row.NativeSessionID = nativeSessionID
		return nil
	}
	// The tracker subscribes before the message is admitted so the turn's
	// first lifecycle events are never ahead of the subscription.
	s.turnTracker.Ensure(inst.ID)
	s.registerProjectionRow(row)
	s.projection.Ensure(inst.ID)

	sendToken := s.historyRecorder.BeginUserSend(row, text, attachedImages, s.now())
	if err := adapter.SendMessage(ctx, ref, agents.SendMessageRequest{
		Text:                 text,
		Model:                model,
		PermissionMode:       row.PermissionMode,
		ExecutionMode:        execMode,
		FormPolicy:           row.FormPolicy,
		Images:               attachedImages,
		OnNativeSessionBound: onBound,
	}); err != nil {
		s.historyRecorder.EndUserSend(row.ID, sendToken, false, row.NativeSessionID)
		return Session{}, fmt.Errorf("%w: send message: %w", ErrBackendFailed, err)
	}
	s.historyRecorder.EndUserSend(row.ID, sendToken, true, row.NativeSessionID)
	if model != "" {
		row.Model = model
	}
	if execMode != "" {
		row.ExecutionMode = execMode
	}
	row.Status = string(SessionActive)
	row.UpdatedAt = s.now()
	if err := s.store.Update(row); err != nil {
		return Session{}, err
	}
	return s.sessionFromModel(row), nil
}

// Interrupt ends the session's current turn. It is idempotent: a session whose
// turn is not running is returned untouched without calling the backend. Only
// the session's own turn is interrupted; the instance and its other sessions
// are unaffected.
func (s *Service) Interrupt(ctx context.Context, projectID uint, sessionID string) (Session, error) {
	row, err := s.loadScoped(projectID, sessionID)
	if err != nil {
		return Session{}, err
	}
	if isCollabRow(row) {
		return Session{}, fmt.Errorf("%w: collaborative session", ErrUnsupportedCapability)
	}
	row = s.reconcile(row)
	inst, err := s.scopedInstance(projectID, row.InstanceID)
	if err != nil {
		return Session{}, err
	}
	if !s.capabilities(inst.Backend).Interrupt {
		return Session{}, fmt.Errorf("%w: interrupt", ErrUnsupportedCapability)
	}
	if s.turnTracker.Of(agents.BackendID(row.Backend), row.NativeSessionID) != TurnRunning {
		return s.sessionFromModel(row), nil
	}
	adapter, err := s.adapter(inst.Backend)
	if err != nil {
		return Session{}, err
	}
	ref := agents.SessionRef{
		InstanceID: row.InstanceID,
		Backend:    agents.BackendID(row.Backend),
		SessionID:  row.NativeSessionID,
		Title:      row.Title,
	}
	if err := adapter.Interrupt(ctx, ref); err != nil {
		return Session{}, fmt.Errorf("%w: interrupt session: %w", ErrBackendFailed, err)
	}
	s.alignTurnState(ctx, inst.Backend, ref)
	return s.sessionFromModel(row), nil
}

// Stop ends the session's own run and marks the session stopped. It is
// session-scoped: the instance keeps running and its other sessions are not
// touched, because each session has its own native run and cancellation. A
// session with a run in flight is interrupted through the adapter first; if
// that fails the session is left as it was. Stopping an instance is a separate
// operation on the instance lifecycle.
func (s *Service) Stop(ctx context.Context, projectID uint, sessionID string) (Session, error) {
	row, err := s.loadScoped(projectID, sessionID)
	if err != nil {
		return Session{}, err
	}
	if isCollabRow(row) {
		if err := s.store.UpdateStatus(row.ID, string(SessionStopped)); err != nil {
			return Session{}, err
		}
		row.Status = string(SessionStopped)
		return s.sessionFromModel(row), nil
	}
	inst, err := s.scopedInstance(projectID, row.InstanceID)
	if err != nil {
		return Session{}, err
	}
	if !s.capabilities(inst.Backend).Interrupt {
		return Session{}, fmt.Errorf("%w: stop", ErrUnsupportedCapability)
	}
	if s.turnTracker.Of(agents.BackendID(row.Backend), row.NativeSessionID) == TurnRunning && instanceRunnable(inst) {
		adapter, err := s.adapter(inst.Backend)
		if err != nil {
			return Session{}, err
		}
		ref := agents.SessionRef{
			InstanceID: row.InstanceID,
			Backend:    agents.BackendID(row.Backend),
			SessionID:  row.NativeSessionID,
			Title:      row.Title,
		}
		if err := adapter.Interrupt(ctx, ref); err != nil {
			return Session{}, fmt.Errorf("%w: stop session: %w", ErrBackendFailed, err)
		}
	}
	if err := s.store.UpdateStatus(row.ID, string(SessionStopped)); err != nil {
		return Session{}, err
	}
	row.Status = string(SessionStopped)
	return s.sessionFromModel(row), nil
}

// SubscribeSession subscribes to live normalized events for a session, filtered to this session.
// The returned channel closes when ctx is done or the underlying instance stream terminates.
func (s *Service) SubscribeSession(ctx context.Context, projectID uint, sessionID string) (<-chan agents.NormalizedEvent, error) {
	row, err := s.loadScoped(projectID, sessionID)
	if err != nil {
		return nil, err
	}
	if row.Status == string(SessionStopped) {
		return nil, fmt.Errorf("%w: session is stopped", ErrInvalidRequest)
	}
	inst, err := s.scopedInstance(projectID, row.InstanceID)
	if err != nil {
		return nil, err
	}
	if !instanceRunnable(inst) {
		return nil, fmt.Errorf("%w: %s is %s", instances.ErrInstanceNotRunning, inst.ID, inst.Status)
	}
	if !s.capabilities(inst.Backend).Streaming {
		return nil, fmt.Errorf("%w: streaming", ErrUnsupportedCapability)
	}

	rawEvents, err := s.instances.Subscribe(ctx, row.InstanceID)
	if err != nil {
		return nil, err
	}

	out := make(chan agents.NormalizedEvent, 64)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-rawEvents:
				if !ok {
					return
				}
				if !matchesSession(row, ev) {
					continue
				}
				if ev.SessionID != "" {
					ev.SessionID = row.ID
				}
				select {
				case out <- ev:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	return out, nil
}

// alignTurnState ensures the tracker aligns with the live agent backend state when opened.
func (s *Service) alignTurnState(ctx context.Context, backend agents.BackendID, ref agents.SessionRef) {
	adapter, err := s.adapter(backend)
	if err != nil {
		return
	}
	if detector, ok := adapter.(agents.SessionTurnDetector); ok {
		running, err := detector.DetectTurn(ctx, ref)
		if err != nil {
			return
		}
		current := s.turnTracker.Of(backend, ref.SessionID)
		if running && current != TurnRunning {
			s.turnTracker.SetWithInstance(backend, ref.SessionID, ref.InstanceID, TurnRunning)
		} else if !running && current == TurnRunning {
			s.turnTracker.Set(backend, ref.SessionID, TurnIdle)
		}
	}
}

// Close gracefully stops the background reconciler and turn projections.
func (s *Service) Close() {
	s.closeOnce.Do(func() {
		s.discardAllPrewarms()
		if s.projection != nil {
			s.projection.Close()
		}
		if s.historyRecorder != nil {
			s.historyRecorder.Close()
		}
		if s.stopReconcile != nil {
			close(s.stopReconcile)
			<-s.reconcileDone
		}
	})
}

// TurnActivity returns the structured step timeline and change summary for the
// requested turn (or the latest turn when turnID is empty). Live/recent turns
// are served from the in-memory TurnProjection; older turns fall back to the
// agent-native transcript via HistoryPage when supported.
func (s *Service) TurnActivity(ctx context.Context, projectID uint, sessionID, turnID string) (TurnActivityResponse, error) {
	row, err := s.loadScoped(projectID, sessionID)
	if err != nil {
		return TurnActivityResponse{}, err
	}
	if isCollabRow(row) {
		return TurnActivityResponse{}, fmt.Errorf("%w: collaborative session", ErrUnsupportedCapability)
	}
	if s.projection != nil {
		if live, ok := s.projection.Activity(row.ID, turnID); ok {
			return *live, nil
		}
	}
	backend := agents.BackendID(row.Backend)
	if !s.capabilities(backend).SessionHistory {
		return TurnActivityResponse{
			TurnID: turnID,
			Phase:  agents.TurnEnded,
			Steps:  []ProgressStep{},
			Source: "history",
		}, nil
	}
	hist, err := s.HistoryPage(ctx, projectID, sessionID, HistoryOptions{
		Limit:         200,
		IncludeImages: false,
	})
	if err != nil {
		return TurnActivityResponse{}, err
	}
	return SummarizeHistoryToActivity(hist.Events, turnID), nil
}

// runReconciler periodically inspects active sessions and clears stale running states.
func (s *Service) runReconciler() {
	defer close(s.reconcileDone)
	ticker := time.NewTicker(s.reconcileInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopReconcile:
			return
		case <-ticker.C:
			s.reconcileRunningTurns()
		}
	}
}

// reconcileRunningTurns probes each session currently marked as running.
// If the backend agent is actually idle, it aligns the tracker and notifies subscribers.
func (s *Service) reconcileRunningTurns() {
	running := s.turnTracker.RunningSessions()
	if len(running) == 0 {
		return
	}

	for _, item := range running {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		ref := agents.SessionRef{
			InstanceID: item.InstanceID,
			Backend:    item.Backend,
			SessionID:  item.NativeID,
		}
		if ref.InstanceID == "" {
			if row, err := s.store.GetByNative(0, string(item.Backend), item.NativeID); err == nil {
				ref.InstanceID = row.InstanceID
			}
		}
		if ref.InstanceID == "" {
			cancel()
			continue
		}

		adapter, err := s.adapter(item.Backend)
		if err != nil {
			cancel()
			continue
		}

		if detector, ok := adapter.(agents.SessionTurnDetector); ok {
			isRunning, detectErr := detector.DetectTurn(ctx, ref)
			if detectErr == nil && !isRunning {
				s.turnTracker.Set(item.Backend, item.NativeID, TurnIdle)
				s.TouchInteraction(item.Backend, item.NativeID, s.now())
				if s.eventBus != nil {
					s.eventBus.BroadcastTurnEnded(item.NativeID)
				}
			}
		}
		cancel()
	}
}

// matchesSession reports whether an event belongs to the session: a
// session-scoped event for its native id, or an instance-scoped event (empty
// session id) that applies to every session of the instance. Strict session-scoped
// event types (interactions, messages, turns, tool activity) are never broadcast
// to other sessions even if their session id happens to be empty.
func matchesSession(row database.AgentSession, ev agents.NormalizedEvent) bool {
	if isSessionStrictEvent(ev.Type) {
		return ev.SessionID == row.NativeSessionID
	}
	return ev.SessionID == "" || ev.SessionID == row.NativeSessionID
}

func isSessionStrictEvent(eventType agents.EventType) bool {
	switch eventType {
	case agents.EventInteraction, agents.EventTurn, agents.EventMessage,
		agents.EventToolCall, agents.EventToolResult:
		return true
	default:
		return false
	}
}

// markDisconnected marks an active session disconnected after its stream ends.
func (s *Service) markDisconnected(row database.AgentSession) {
	if row.Status != string(SessionActive) {
		return
	}
	if err := s.store.UpdateStatus(row.ID, string(SessionDisconnected)); err != nil {
		return
	}
}

// reconcile keeps an indexed session's status in step with its instance's
// lifecycle, persisting the change so listings and later reads stay
// consistent. An explicitly stopped session stays stopped; any other session
// becomes active when its instance is runnable and disconnected otherwise.
func (s *Service) reconcile(row database.AgentSession) database.AgentSession {
	if row.Status == string(SessionStopped) || isCollabRow(row) {
		return row
	}
	inst, err := s.instances.Get(row.InstanceID)
	if err != nil || inst.ProjectID != row.ProjectID || !instanceRunnable(inst) {
		return s.setStatus(row, SessionDisconnected)
	}
	return s.setStatus(row, SessionActive)
}

// reconcileIndexed is reconcile against an already-loaded instance index, so a
// listing reconciles every session without a per-row instance lookup.
func (s *Service) reconcileIndexed(row database.AgentSession, index map[string]instances.Instance) database.AgentSession {
	if row.Status == string(SessionStopped) || isCollabRow(row) {
		return row
	}
	inst, ok := index[row.InstanceID]
	if !ok || inst.ProjectID != row.ProjectID || !instanceRunnable(inst) {
		return s.setStatus(row, SessionDisconnected)
	}
	return s.setStatus(row, SessionActive)
}

// setStatus persists status when it differs and returns the updated row.
func (s *Service) setStatus(row database.AgentSession, status SessionStatus) database.AgentSession {
	if row.Status == string(status) {
		return row
	}
	if err := s.store.UpdateStatus(row.ID, string(status)); err != nil {
		// Best effort: the in-memory status is still returned so the caller
		// sees the reconciled state even if the write failed.
	}
	row.Status = string(status)
	return row
}
