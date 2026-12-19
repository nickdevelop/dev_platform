package sessions

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"devplatform/internal/app/database"
	"devplatform/internal/app/instances"
	"devplatform/internal/app/sessions/store"
	"devplatform/internal/core/agents"
	"devplatform/internal/core/textutil"
)

// List returns a project's indexed sessions, reconciled against the current
// instance lifecycle so a stale session is reported disconnected rather than
// as if it were still usable.
func (s *Service) List(projectID uint) ([]Session, error) {
	rows, err := s.store.List(projectID)
	if err != nil {
		return nil, err
	}
	return s.reconcileList(projectID, rows), nil
}

// ListPaged returns a paged slice of a project's sessions, ordered by
// recent activity (updated_at DESC), alongside the total count.
// When limit <= 0, all sessions are returned.
func (s *Service) ListPaged(projectID uint, limit, offset int) ([]Session, int, error) {
	rows, total, err := s.store.ListPaged(projectID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	return s.reconcileList(projectID, rows), total, nil
}

// ListPagedFiltered returns a filtered and paged slice of a project's sessions.
func (s *Service) ListPagedFiltered(projectID uint, limit, offset int, filter store.ListFilter) ([]Session, int, error) {
	rows, total, err := s.store.ListPagedFiltered(projectID, limit, offset, filter)
	if err != nil {
		return nil, 0, err
	}
	return s.reconcileList(projectID, rows), total, nil
}

func (s *Service) reconcileList(projectID uint, rows []database.AgentSession) []Session {
	if len(rows) == 0 {
		return []Session{}
	}
	index, err := s.instanceIndex(projectID)
	if err != nil {
		// Preserve the previous best-effort behavior when the instance list
		// cannot be read: fall back to one lookup per row.
		out := make([]Session, 0, len(rows))
		for _, row := range rows {
			row = s.reconcile(row)
			out = append(out, s.sessionFromModel(row))
		}
		return out
	}
	for _, inst := range index {
		if instanceRunnable(inst) {
			s.turnTracker.Ensure(inst.ID)
			s.projection.Ensure(inst.ID)
		}
	}
	out := make([]Session, 0, len(rows))
	for _, row := range rows {
		row = s.reconcileIndexed(row, index)
		out = append(out, s.sessionFromModel(row))
	}
	return out
}

// ListRecent returns recent sessions across all non-system projects,
// excluding task/collaborative child sessions, and optionally prioritizing
// running turns and pending interactions.
func (s *Service) ListRecent(ctx context.Context, limit int, includeRunning bool) ([]RecentSessionItem, int, error) {
	if s.recentStore == nil {
		return []RecentSessionItem{}, 0, nil
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	var excludeIDs []string
	excludeSet := make(map[string]struct{})
	if s.taskSessionIDsFn != nil {
		if ids, err := s.taskSessionIDsFn(); err == nil && len(ids) > 0 {
			excludeIDs = ids
			for _, id := range ids {
				excludeSet[id] = struct{}{}
			}
		}
	}

	fetchLimit := limit * 4
	if fetchLimit < 100 {
		fetchLimit = 100
	}
	rows, err := s.recentStore.ListRecent(fetchLimit, excludeIDs)
	if err != nil {
		return nil, 0, err
	}
	if len(rows) == 0 {
		return []RecentSessionItem{}, 0, nil
	}

	// Index instances once per project to avoid N+1 lookups.
	projectInstances := make(map[uint]map[string]instances.Instance)
	for _, row := range rows {
		if _, exists := projectInstances[row.ProjectID]; exists {
			continue
		}
		idx, idxErr := s.instanceIndex(row.ProjectID)
		if idxErr == nil {
			for _, inst := range idx {
				if instanceRunnable(inst) {
					s.turnTracker.Ensure(inst.ID)
					s.projection.Ensure(inst.ID)
				}
			}
			projectInstances[row.ProjectID] = idx
		} else {
			projectInstances[row.ProjectID] = nil
		}
	}

	items := make([]RecentSessionItem, 0, len(rows))
	for _, r := range rows {
		if _, excluded := excludeSet[r.ID]; excluded {
			continue
		}
		row := r.AgentSession
		idx := projectInstances[row.ProjectID]
		if idx != nil {
			row = s.reconcileIndexed(row, idx)
		} else {
			row = s.reconcile(row)
		}
		sess := s.sessionFromModel(row)
		pendingCount := 0
		if sess.Kind != SessionKindCollab && sess.Status == SessionActive && idx != nil {
			if inst, ok := idx[row.InstanceID]; ok && instanceRunnable(inst) {
				pendingCount = s.countPendingInteractions(ctx, agents.SessionRef{
					InstanceID: row.InstanceID,
					Backend:    agents.BackendID(row.Backend),
					SessionID:  row.NativeSessionID,
					Title:      row.Title,
				})
			}
		}
		items = append(items, RecentSessionItem{
			Session:             sess,
			ProjectName:         r.ProjectName,
			PendingInteractions: pendingCount,
		})
	}

	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if includeRunning {
			aPin := a.PendingInteractions > 0 || a.Turn == TurnRunning
			bPin := b.PendingInteractions > 0 || b.Turn == TurnRunning
			if aPin != bPin {
				return aPin
			}
			if aPin && (a.PendingInteractions > 0) != (b.PendingInteractions > 0) {
				return a.PendingInteractions > 0
			}
		}
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			return a.UpdatedAt.After(b.UpdatedAt)
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ID > b.ID
	})

	total := len(items)
	if len(items) > limit {
		items = items[:limit]
	}
	return items, total, nil
}

func (s *Service) countPendingInteractions(ctx context.Context, ref agents.SessionRef) int {
	if !s.capabilities(ref.Backend).ToolConfirmation {
		return 0
	}
	replier, err := s.replierFor(ref.Backend, "tool confirmation")
	if err != nil {
		return 0
	}
	subCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	count := 0
	if perms, err := replier.ListPermissions(subCtx, ref); err == nil {
		count += len(perms)
	}
	if forms, err := replier.ListForms(subCtx, ref); err == nil {
		count += len(forms)
	}
	return count
}

// ListByTurn returns the sessions of a project that match the requested turn state.
func (s *Service) ListByTurn(projectID uint, turn TurnState) ([]Session, error) {
	all, err := s.List(projectID)
	if err != nil {
		return nil, err
	}
	out := make([]Session, 0)
	for _, entry := range all {
		if entry.Turn == turn {
			out = append(out, entry)
		}
	}
	return out, nil
}

// instanceIndex returns a project's instances keyed by id, loaded in one query
// so a session list does not issue one Get per row (finding: reconcile N+1).
func (s *Service) instanceIndex(projectID uint) (map[string]instances.Instance, error) {
	list, err := s.instances.List(projectID)
	if err != nil {
		return nil, err
	}
	index := make(map[string]instances.Instance, len(list))
	for _, inst := range list {
		index[inst.ID] = inst
	}
	return index, nil
}

// Get returns one session, refusing ids outside the authorized project.
func (s *Service) Get(projectID uint, sessionID string) (Session, error) {
	row, err := s.loadScoped(projectID, sessionID)
	if err != nil {
		return Session{}, err
	}
	row = s.reconcile(row)
	return s.sessionFromModel(row), nil
}

func isCollabRow(row database.AgentSession) bool {
	return row.Kind == string(SessionKindCollab)
}

// IndexCollabSession indexes a collaborative team session in the shared session
// index without attaching an agent runtime instance or backend adapter.
func (s *Service) IndexCollabSession(input CollabSessionInput) (Session, error) {
	if input.ProjectID == 0 || strings.TrimSpace(input.NativeSessionID) == "" {
		return Session{}, fmt.Errorf("%w: projectId and nativeSessionId are required", ErrInvalidRequest)
	}
	randBytes := make([]byte, 8)
	_, _ = rand.Read(randBytes)
	id := fmt.Sprintf("collab-%x-%d", randBytes, input.TaskID)
	now := s.now()
	row := database.AgentSession{
		ID:              id,
		ProjectID:       input.ProjectID,
		Kind:            string(SessionKindCollab),
		Backend:         "",
		InstanceID:      fmt.Sprintf("group-%d", input.GroupID),
		WorktreeID:      input.WorktreeID,
		NativeSessionID: input.NativeSessionID,
		Title:           input.Title,
		Model:           input.Model,
		Status:          string(SessionActive),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := s.store.Create(row); err != nil {
		return Session{}, err
	}
	return s.sessionFromModel(row), nil
}

// GetCollabSession loads one collaborative session by ID.
func (s *Service) GetCollabSession(sessionID string) (Session, error) {
	row, err := s.store.GetByID(sessionID)
	if err != nil {
		return Session{}, err
	}
	if !isCollabRow(row) {
		return Session{}, fmt.Errorf("%w: not a collaborative session", ErrInvalidRequest)
	}
	return s.sessionFromModel(row), nil
}

// TouchCollabSession refreshes updated_at and optional title/status for a
// collaborative session matched by its native task token.
func (s *Service) TouchCollabSession(nativeSessionID, title string, status SessionStatus) {
	_ = s.store.TouchCollabByNative(nativeSessionID, title, string(status), s.now())
}

// Delete removes one session from the platform's index. The agent-native
// transcript is the agent's and is never touched, so a later discovery of the
// same native session indexes it again; the delete only forgets it here.
func (s *Service) Delete(projectID uint, sessionID string) error {
	row, err := s.loadScoped(projectID, sessionID)
	if err != nil {
		return err
	}
	if err := s.store.Delete(row.ID); err != nil {
		return err
	}
	if isCollabRow(row) {
		return nil
	}
	// The turn tracker is keyed by native session; drop the entry so a later
	// re-index of the same native session starts from a clean state.
	s.turnTracker.Forget(agents.BackendID(row.Backend), row.NativeSessionID)
	s.projection.ForgetSession(row.ID)
	s.historyRecorder.ForgetSession(row.ID)
	s.deleteSessionHistoryImages(row.ID)
	return nil
}

// DeleteIndexByNative removes every index row of one backend's given native
// sessions and forgets their tracked turns. The backend arrives as a
// parameter, so the method stays free of backend ids; it backs the platform
// side of transcript data management for backends that own their session
// data, where removing the transcript must also remove the index row.
func (s *Service) DeleteIndexByNative(backend agents.BackendID, nativeIDs []string) error {
	if backend == "" || len(nativeIDs) == 0 {
		return nil
	}
	deletedIDs, err := s.store.DeleteBackendNatives(string(backend), nativeIDs)
	if err != nil {
		return err
	}
	for _, native := range nativeIDs {
		s.turnTracker.Forget(backend, native)
	}
	for _, id := range deletedIDs {
		s.projection.ForgetSession(id)
		s.historyRecorder.ForgetSession(id)
		s.deleteSessionHistoryImages(id)
	}
	return nil
}

// CreateOutcome reports the result of creating a session with an optional
// first message. A failed first message leaves the session usable — the
// MessageError carries the failure code and the user sends again from the
// composer — so the create itself still succeeds.
type CreateOutcome struct {
	Session Session
	// MessageError is the error code of a failed first message; empty when
	// the message was admitted or none was requested.
	MessageError string
}

// CreateOptions configures a newly created session including optional
// platform metadata (e.g. bot channel source binding and permission override).
type CreateOptions struct {
	ProjectID      uint
	WorktreeID     uint
	Backend        agents.BackendID
	Title          string
	Message        string
	Model          string
	Images         []agents.ImageAttachment
	Source         string
	BotChannelID   uint
	PermissionMode string
	ExecutionMode  string
	FormPolicy     string
	DraftID        string
}

type prewarmSlotKey struct {
	projectID  uint
	worktreeID uint
	backend    agents.BackendID
}

type prewarmDraftEntry struct {
	slot       prewarmSlotKey
	instanceID string
	draftID    string
	createdAt  time.Time
}

const prewarmDraftTTL = 15 * time.Minute

// PrewarmOutcome reports the live models and native commands discovered when
// pre-opening a reusable draft session before the user sends the first turn.
type PrewarmOutcome struct {
	Supported    bool                     `json:"supported"`
	DraftID      string                   `json:"draftId,omitempty"`
	Models       []agents.ModelInfo       `json:"models,omitempty"`
	Commands     []agents.PlatformCommand `json:"commands,omitempty"`
	DefaultModel string                   `json:"defaultModel,omitempty"`
}

// PrewarmSession pre-opens a lightweight draft session on a backend that
// declares Capabilities.SessionPrewarm, replacing any previous unused draft in
// the same (project, worktree, backend) slot and pruning stale drafts.
func (s *Service) PrewarmSession(
	ctx context.Context,
	projectID uint,
	worktreeID uint,
	backend agents.BackendID,
	previousDraftID string,
) (PrewarmOutcome, error) {
	if !backend.Valid() {
		return PrewarmOutcome{}, fmt.Errorf("%w: backend is required", ErrInvalidRequest)
	}
	if s.agentDisabled(backend) {
		return PrewarmOutcome{}, fmt.Errorf("%w: %q", ErrAgentDisabled, backend)
	}
	if !s.capabilities(backend).SessionPrewarm {
		if previousDraftID != "" {
			_ = s.DiscardPrewarmSession(ctx, projectID, previousDraftID)
		}
		return PrewarmOutcome{Supported: false}, nil
	}
	adapter, err := s.adapter(backend)
	if err != nil {
		return PrewarmOutcome{}, err
	}
	prewarmer, ok := adapter.(agents.SessionPrewarmer)
	if !ok {
		return PrewarmOutcome{Supported: false}, nil
	}

	if previousDraftID != "" {
		_ = s.DiscardPrewarmSession(ctx, projectID, previousDraftID)
	}
	slot := prewarmSlotKey{projectID: projectID, worktreeID: worktreeID, backend: backend}
	s.discardSlotDraft(ctx, slot)
	s.pruneStalePrewarms(ctx)

	inst, err := s.instanceForBackend(ctx, projectID, worktreeID, backend)
	if err != nil {
		return PrewarmOutcome{}, err
	}
	if !instanceRunnable(inst) {
		return PrewarmOutcome{}, fmt.Errorf("%w: %s is %s", instances.ErrInstanceNotRunning, inst.ID, inst.Status)
	}

	res, err := prewarmer.PrewarmSession(ctx, inst.ID, agents.PrewarmSessionOptions{})
	if err != nil {
		return PrewarmOutcome{}, fmt.Errorf("%w: prewarm session: %w", ErrBackendFailed, err)
	}
	if res == nil || res.DraftID == "" {
		return PrewarmOutcome{Supported: false}, nil
	}

	s.prewarmMu.Lock()
	if s.prewarmSlots == nil {
		s.prewarmSlots = make(map[prewarmSlotKey]prewarmDraftEntry)
	}
	if s.prewarmByID == nil {
		s.prewarmByID = make(map[string]prewarmSlotKey)
	}
	s.prewarmSlots[slot] = prewarmDraftEntry{
		slot:       slot,
		instanceID: inst.ID,
		draftID:    res.DraftID,
		createdAt:  s.now(),
	}
	s.prewarmByID[res.DraftID] = slot
	s.prewarmMu.Unlock()

	return PrewarmOutcome{
		Supported:    true,
		DraftID:      res.DraftID,
		Models:       res.Models,
		Commands:     res.Commands,
		DefaultModel: res.DefaultModel,
	}, nil
}

// DiscardPrewarmSession releases an unused prewarmed draft session.
func (s *Service) DiscardPrewarmSession(ctx context.Context, projectID uint, draftID string) error {
	id := strings.TrimSpace(draftID)
	if id == "" {
		return nil
	}
	s.prewarmMu.Lock()
	slot, ok := s.prewarmByID[id]
	if !ok || (projectID != 0 && slot.projectID != projectID) {
		s.prewarmMu.Unlock()
		return nil
	}
	entry := s.prewarmSlots[slot]
	delete(s.prewarmByID, id)
	if entry.draftID == id {
		delete(s.prewarmSlots, slot)
	}
	s.prewarmMu.Unlock()

	return s.discardEntry(ctx, entry)
}

func (s *Service) consumePrewarmDraft(draftID string) {
	id := strings.TrimSpace(draftID)
	if id == "" {
		return
	}
	s.prewarmMu.Lock()
	if slot, ok := s.prewarmByID[id]; ok {
		delete(s.prewarmByID, id)
		if cur, exists := s.prewarmSlots[slot]; exists && cur.draftID == id {
			delete(s.prewarmSlots, slot)
		}
	}
	s.prewarmMu.Unlock()
}

func (s *Service) discardSlotDraft(ctx context.Context, slot prewarmSlotKey) {
	s.prewarmMu.Lock()
	entry, ok := s.prewarmSlots[slot]
	if ok {
		delete(s.prewarmSlots, slot)
		delete(s.prewarmByID, entry.draftID)
	}
	s.prewarmMu.Unlock()
	if ok {
		_ = s.discardEntry(ctx, entry)
	}
}

func (s *Service) pruneStalePrewarms(ctx context.Context) {
	cutoff := s.now().Add(-prewarmDraftTTL)
	s.prewarmMu.Lock()
	var stale []prewarmDraftEntry
	for slot, entry := range s.prewarmSlots {
		if entry.createdAt.Before(cutoff) {
			stale = append(stale, entry)
			delete(s.prewarmSlots, slot)
			delete(s.prewarmByID, entry.draftID)
		}
	}
	s.prewarmMu.Unlock()
	for _, entry := range stale {
		_ = s.discardEntry(ctx, entry)
	}
}

func (s *Service) discardAllPrewarms() {
	s.prewarmMu.Lock()
	entries := make([]prewarmDraftEntry, 0, len(s.prewarmSlots))
	for slot, entry := range s.prewarmSlots {
		entries = append(entries, entry)
		delete(s.prewarmSlots, slot)
		delete(s.prewarmByID, entry.draftID)
	}
	s.prewarmMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, entry := range entries {
		_ = s.discardEntry(ctx, entry)
	}
}

func (s *Service) discardEntry(ctx context.Context, entry prewarmDraftEntry) error {
	if entry.draftID == "" || entry.instanceID == "" {
		return nil
	}
	adapter, err := s.adapter(entry.slot.backend)
	if err != nil {
		return nil
	}
	prewarmer, ok := adapter.(agents.SessionPrewarmer)
	if !ok {
		return nil
	}
	return prewarmer.DiscardPrewarmSession(ctx, entry.instanceID, entry.draftID)
}

// Create starts a new agent-native session for the project's backend.
func (s *Service) Create(ctx context.Context, projectID uint, backend agents.BackendID, title, message, model string, images ...[]agents.ImageAttachment) (CreateOutcome, error) {
	return s.CreateInWorktree(ctx, projectID, 0, backend, title, message, model, images...)
}

// CreateInWorktree starts a new agent-native session in the project's main
// checkout (worktreeID 0) or one of its git worktrees. It reuses the most
// recently created running instance of that backend in the same worktree and
// starts one when none is running, then indexes the new session. The rest of
// the behavior matches Create.
func (s *Service) CreateInWorktree(ctx context.Context, projectID uint, worktreeID uint, backend agents.BackendID, title, message, model string, images ...[]agents.ImageAttachment) (CreateOutcome, error) {
	var imgs []agents.ImageAttachment
	if len(images) > 0 {
		imgs = images[0]
	}
	return s.CreateWithOptions(ctx, CreateOptions{
		ProjectID:  projectID,
		WorktreeID: worktreeID,
		Backend:    backend,
		Title:      title,
		Message:    message,
		Model:      model,
		Images:     imgs,
	})
}

// CreateWithOptions creates a new agent-native session with full platform options.
func (s *Service) CreateWithOptions(ctx context.Context, opts CreateOptions) (CreateOutcome, error) {
	if !opts.Backend.Valid() {
		return CreateOutcome{}, fmt.Errorf("%w: backend is required", ErrInvalidRequest)
	}
	if s.agentDisabled(opts.Backend) {
		return CreateOutcome{}, fmt.Errorf("%w: %q", ErrAgentDisabled, opts.Backend)
	}
	inst, err := s.instanceForBackend(ctx, opts.ProjectID, opts.WorktreeID, opts.Backend)
	if err != nil {
		return CreateOutcome{}, err
	}
	if !instanceRunnable(inst) {
		return CreateOutcome{}, fmt.Errorf("%w: %s is %s", instances.ErrInstanceNotRunning, inst.ID, inst.Status)
	}
	if opts.Model != "" && !s.capabilities(inst.Backend).ModelSelection {
		return CreateOutcome{}, fmt.Errorf("%w: model selection", ErrUnsupportedCapability)
	}
	execMode, err := s.validateExecutionMode(inst.Backend, opts.ExecutionMode)
	if err != nil {
		return CreateOutcome{}, err
	}
	formPolicy := strings.TrimSpace(opts.FormPolicy)
	if formPolicy == "" {
		formPolicy = agents.FormPolicyDisabled
	}
	adapter, err := s.adapter(inst.Backend)
	if err != nil {
		return CreateOutcome{}, err
	}
	if inst.WorktreeID != opts.WorktreeID {
		// Defensive: a mismatched instance would run the session in the wrong
		// working tree, which is worse than refusing the create.
		return CreateOutcome{}, fmt.Errorf("%w: instance worktree mismatch", ErrInvalidRequest)
	}
	// Backends do not name new sessions themselves (pi only records a name
	// when one is given), so an untitled first message names the session the
	// same way a first composer message would.
	message := strings.TrimSpace(opts.Message)
	title := opts.Title
	if title == "" && message != "" {
		// A role/flow prompt block leads the message; the title comes from the
		// user's own input so sessions sharing one prompt stay distinguishable.
		title = textutil.DeriveSessionTitle(message)
	}
	createOpts := agents.CreateSessionOptions{
		Title:          title,
		Model:          opts.Model,
		PermissionMode: strings.TrimSpace(opts.PermissionMode),
		ExecutionMode:  execMode,
		DraftID:        strings.TrimSpace(opts.DraftID),
	}
	s.consumePrewarmDraft(opts.DraftID)
	ref, err := adapter.CreateSession(ctx, inst.ID, createOpts)
	if err != nil {
		if newInst, startErr := s.instances.StartInWorktree(ctx, opts.ProjectID, opts.WorktreeID, opts.Backend); startErr == nil && newInst.ID != inst.ID {
			inst = newInst
			ref, err = adapter.CreateSession(ctx, inst.ID, createOpts)
		}
	}
	if err != nil {
		return CreateOutcome{}, fmt.Errorf("%w: create session: %w", ErrBackendFailed, err)
	}
	if ref == nil {
		return CreateOutcome{}, fmt.Errorf("%w: adapter returned no session", ErrBackendFailed)
	}
	if err := validateRef(ref, inst); err != nil {
		return CreateOutcome{}, err
	}
	// The tracker subscribes before the message is admitted so the turn's
	// first lifecycle events are never ahead of the subscription.
	s.turnTracker.Ensure(inst.ID)
	row, err := s.indexRefWithMeta(
		opts.ProjectID,
		inst,
		*ref,
		SessionActive,
		strings.TrimSpace(opts.Source),
		opts.BotChannelID,
		strings.TrimSpace(opts.PermissionMode),
		execMode,
		formPolicy,
	)
	if err != nil {
		return CreateOutcome{}, err
	}
	if opts.Model != "" {
		_ = s.store.UpdateModel(row.ID, opts.Model)
		row.Model = opts.Model
	}
	s.registerProjectionSession(row)
	s.projection.Ensure(inst.ID)
	outcome := CreateOutcome{Session: row}
	onBound := func(nativeSessionID string) error {
		if nativeSessionID == outcome.Session.NativeSessionID {
			return nil
		}
		if err := s.bindNativeSession(row.ID, nativeSessionID); err != nil {
			return err
		}
		outcome.Session.NativeSessionID = nativeSessionID
		return nil
	}
	if message != "" || len(opts.Images) > 0 {
		sendToken := s.historyRecorder.BeginUserSend(database.AgentSession{
			ID:              row.ID,
			ProjectID:       row.ProjectID,
			WorktreeID:      row.WorktreeID,
			InstanceID:      row.InstanceID,
			Backend:         string(row.Backend),
			NativeSessionID: row.NativeSessionID,
		}, message, opts.Images, s.now())
		if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{
			Text:                 message,
			Images:               opts.Images,
			PermissionMode:       strings.TrimSpace(opts.PermissionMode),
			ExecutionMode:        execMode,
			FormPolicy:           formPolicy,
			OnNativeSessionBound: onBound,
		}); err != nil {
			s.historyRecorder.EndUserSend(row.ID, sendToken, false, outcome.Session.NativeSessionID)
			// The session stays; the workbench pre-fills the composer and
			// reports the failure so the user can send again.
			outcome.MessageError = "agent_operation_failed"
		} else {
			s.historyRecorder.EndUserSend(row.ID, sendToken, true, outcome.Session.NativeSessionID)
		}
	}
	return outcome, nil
}

// instanceForBackend returns the project's most recently created running
// instance of the backend, starting one when none is running. The project's
// backend enable/disable configuration is enforced by Start, whose refusals and
// failures the caller surfaces unchanged. When no instance runs and the backend's
// machine-level service is down, the call is refused with ErrServiceNotRunning:
// starting the service is an operator's decision, not this request's to make.
func (s *Service) instanceForBackend(ctx context.Context, projectID uint, worktreeID uint, backend agents.BackendID) (instances.Instance, error) {
	list, err := s.instances.List(projectID)
	if err != nil {
		return instances.Instance{}, err
	}
	var chosen instances.Instance
	found := false
	for _, inst := range list {
		// List is in creation order, so the last match is the most recent.
		if inst.Backend == backend && inst.WorktreeID == worktreeID && inst.Status == agents.InstanceRunning {
			chosen = inst
			found = true
		}
	}
	if found {
		return chosen, nil
	}
	return s.instances.StartInWorktree(ctx, projectID, worktreeID, backend)
}

// Continue re-attaches to an indexed native session and makes it usable
// again. A session whose instance is gone — the state a platform restart
// leaves behind — is rebound onto a freshly started instance in the same
// project, because the user asked to continue the conversation, not to repair
// the platform. A backend without continue support is refused with a clear
// reason rather than presented as usable.
func (s *Service) Continue(ctx context.Context, projectID uint, sessionID string) (Session, error) {
	row, err := s.loadScoped(projectID, sessionID)
	if err != nil {
		return Session{}, err
	}
	row = s.reconcile(row)

	if isCollabRow(row) {
		return s.sessionFromModel(row), nil
	}

	backend := agents.BackendID(row.Backend)
	if s.agentDisabled(backend) {
		return Session{}, fmt.Errorf("%w: %q", ErrAgentDisabled, backend)
	}
	if !s.capabilities(backend).SessionContinue {
		return Session{}, fmt.Errorf("%w: session continue", ErrUnsupportedCapability)
	}

	inst, err := s.scopedInstance(projectID, row.InstanceID)
	if err != nil && !errors.Is(err, instances.ErrInstanceNotFound) {
		return Session{}, err
	}
	if err != nil || !instanceRunnable(inst) {
		inst, err = s.instanceForBackend(ctx, projectID, row.WorktreeID, backend)
		if err != nil {
			return Session{}, err
		}
		row.InstanceID = inst.ID
	}

	adapter, err := s.adapter(backend)
	if err != nil {
		return Session{}, err
	}
	ref := agents.SessionRef{
		InstanceID: row.InstanceID,
		Backend:    backend,
		SessionID:  row.NativeSessionID,
		Title:      row.Title,
	}
	updated, err := adapter.ContinueSession(ctx, ref)
	if err != nil {
		if newInst, startErr := s.instanceForBackend(ctx, projectID, row.WorktreeID, backend); startErr == nil && newInst.ID != inst.ID {
			inst = newInst
			row.InstanceID = inst.ID
			ref.InstanceID = inst.ID
			updated, err = adapter.ContinueSession(ctx, ref)
		}
	}
	if err != nil {
		return Session{}, fmt.Errorf("%w: continue session: %w", ErrBackendFailed, err)
	}
	if updated == nil {
		return Session{}, fmt.Errorf("%w: adapter returned no session", ErrBackendFailed)
	}
	if err := validateRef(updated, inst); err != nil {
		return Session{}, err
	}
	if updated.Title != "" {
		row.Title = updated.Title
	}
	row.Status = string(SessionActive)
	// Opening a session is not an interaction: the re-attach must not refresh the
	// row's updated_at, the last-interaction time the session list sorts by.
	if err := s.store.UpdateOnContinue(row); err != nil {
		return Session{}, err
	}
	s.turnTracker.Ensure(inst.ID)
	s.registerProjectionRow(row)
	s.projection.Ensure(inst.ID)
	s.alignTurnState(ctx, backend, ref)
	return s.sessionFromModel(row), nil
}

// indexRef persists a new index row for a native session. A create that loses a
// concurrent race for the same (instance, native) pair is resolved
// idempotently: the already-indexed row is returned instead of surfacing a 500
// from the unique-index violation.
func (s *Service) indexRef(projectID uint, inst instances.Instance, ref agents.SessionRef, status SessionStatus) (Session, error) {
	return s.indexRefWithMeta(projectID, inst, ref, status, "", 0, "", "", agents.FormPolicyDisabled)
}

func (s *Service) indexRefWithMeta(projectID uint, inst instances.Instance, ref agents.SessionRef, status SessionStatus, source string, botChannelID uint, permissionMode string, executionMode string, formPolicy string) (Session, error) {
	row, err := s.newSessionRow(projectID, inst, ref, status)
	if err != nil {
		return Session{}, err
	}
	row.Source = source
	row.BotChannelID = botChannelID
	row.PermissionMode = permissionMode
	row.ExecutionMode = executionMode
	row.FormPolicy = formPolicy
	if err := s.store.Create(row); err != nil {
		if existing, getErr := s.store.GetByNative(projectID, string(inst.Backend), ref.SessionID); getErr == nil {
			return s.sessionFromModel(existing), nil
		}
		return Session{}, err
	}
	return s.sessionFromModel(row), nil
}

// bindNativeSession records the native id a pending session acquired on its
// first turn, so the index, the event subscriptions and later turns agree on it.
func (s *Service) bindNativeSession(rowID, nativeSessionID string) error {
	if err := s.store.UpdateNativeSessionID(rowID, nativeSessionID); err != nil {
		return fmt.Errorf("bind native session: %w", err)
	}
	if s.eventBus != nil {
		s.eventBus.RebindNativeSession(rowID, nativeSessionID)
	}
	if s.projection != nil {
		s.projection.RebindNativeSession(rowID, nativeSessionID)
	}
	if s.historyRecorder != nil {
		s.historyRecorder.RebindNativeSession(rowID, nativeSessionID)
	}
	return nil
}

func (s *Service) registerProjectionSession(sess Session) {
	if s.projection == nil || sess.ID == "" || sess.Kind == SessionKindCollab {
		return
	}
	s.projection.RegisterSession(sessionMeta{
		sessionID:       sess.ID,
		projectID:       sess.ProjectID,
		worktreeID:      sess.WorktreeID,
		instanceID:      sess.InstanceID,
		backend:         sess.Backend,
		nativeSessionID: sess.NativeSessionID,
	})
}

func (s *Service) registerProjectionRow(row database.AgentSession) {
	if s.projection == nil || row.ID == "" || isCollabRow(row) {
		return
	}
	s.projection.RegisterSession(sessionMeta{
		sessionID:       row.ID,
		projectID:       row.ProjectID,
		worktreeID:      row.WorktreeID,
		instanceID:      row.InstanceID,
		backend:         agents.BackendID(row.Backend),
		nativeSessionID: row.NativeSessionID,
	})
}

// newSessionRow builds a fresh index row for a native session.
func (s *Service) newSessionRow(projectID uint, inst instances.Instance, ref agents.SessionRef, status SessionStatus) (database.AgentSession, error) {
	id, err := s.newID()
	if err != nil {
		return database.AgentSession{}, fmt.Errorf("sessions: allocate id: %w", err)
	}
	title := ref.Title
	if title == "" {
		// A discovered session pi never named still deserves its first
		// message as a display title.
		title = ref.Preview
	}
	now := s.now()
	return database.AgentSession{
		ID:              id,
		ProjectID:       projectID,
		Backend:         string(inst.Backend),
		InstanceID:      inst.ID,
		WorktreeID:      inst.WorktreeID,
		NativeSessionID: ref.SessionID,
		Title:           title,
		Status:          string(status),
		CreatedAt:       now,
		UpdatedAt:       now,
	}, nil
}
