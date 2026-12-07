package acp

import (
	"context"
	"fmt"
	"sync"
	"time"

	"devplatform/internal/core/agents"
)

type subscriber struct {
	in   chan agents.NormalizedEvent
	out  chan agents.NormalizedEvent
	done chan struct{}
}

func newSubscriber() *subscriber {
	return &subscriber{
		in:   make(chan agents.NormalizedEvent, 128),
		out:  make(chan agents.NormalizedEvent, 128),
		done: make(chan struct{}),
	}
}

func (s *subscriber) forward() {
	defer close(s.out)
	for ev := range s.in {
		select {
		case s.out <- ev:
		case <-s.done:
			return
		}
	}
}

func (s *subscriber) watch(ctx context.Context, inst *instance) {
	select {
	case <-ctx.Done():
	case <-inst.done:
	}
	close(s.done)
	inst.removeSubscriber(s)
}

type instance struct {
	backend   agents.BackendID
	id        string
	directory string
	now       func() time.Time
	ctx       context.Context
	cancel    context.CancelFunc
	done      chan struct{}

	mu       sync.Mutex
	status   agents.InstanceStatus
	closed   bool
	seq      uint64
	subs     map[*subscriber]struct{}
	sessions map[string]*acpSession
	drafts   map[string]*acpSession
	// aliases maps a pending session id to the native id the ACP agent assigned to it.
	aliases map[string]string
	// bindMu serializes child starts so two first turns of one pending session
	// cannot start two conversations.
	bindMu sync.Mutex
}

func newInstance(backend agents.BackendID, id, directory string, now func() time.Time) *instance {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &instance{
		backend:   backend,
		id:        id,
		directory: directory,
		now:       now,
		ctx:       ctx,
		cancel:    cancel,
		status:    agents.InstanceRunning,
		done:      make(chan struct{}),
		subs:      make(map[*subscriber]struct{}),
		sessions:  make(map[string]*acpSession),
		drafts:    make(map[string]*acpSession),
		aliases:   make(map[string]string),
	}
}

func (inst *instance) ensureRunning() error {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.closed || inst.status != agents.InstanceRunning {
		return fmt.Errorf("%s: instance %q is not running", inst.backend, inst.id)
	}
	return nil
}

func (inst *instance) addSubscriber(sub *subscriber) error {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.closed {
		return fmt.Errorf("%s: instance %q is closed", inst.backend, inst.id)
	}
	inst.subs[sub] = struct{}{}
	return nil
}

func (inst *instance) removeSubscriber(sub *subscriber) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if _, ok := inst.subs[sub]; ok {
		delete(inst.subs, sub)
		close(sub.in)
	}
}

func (inst *instance) broadcast(ev agents.NormalizedEvent) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.closed {
		return
	}
	inst.seq++
	ev.Sequence = inst.seq
	if ev.Timestamp.IsZero() {
		ev.Timestamp = inst.now()
	}
	if ev.InstanceID == "" {
		ev.InstanceID = inst.id
	}
	if ev.Backend == "" {
		ev.Backend = inst.backend
	}

	for sub := range inst.subs {
		select {
		case sub.in <- ev:
		default:
			// Drop frame if subscriber is completely stalled.
		}
	}
}

func (inst *instance) getSession(sessionID string) *acpSession {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.sessions[sessionID]
}

// resolve returns the native id behind a session id, following a pending
// session to the conversation it was bound to.
func (inst *instance) resolve(sessionID string) string {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if native, ok := inst.aliases[sessionID]; ok {
		return native
	}
	return sessionID
}

func (inst *instance) setAlias(pendingID, nativeID string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.aliases[pendingID] = nativeID
}

func (inst *instance) setSession(sessionID string, s *acpSession) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.sessions[sessionID] = s
}

func (inst *instance) removeSession(sessionID string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	delete(inst.sessions, sessionID)
}

func (inst *instance) setDraft(draftID string, s *acpSession) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.drafts[draftID] = s
}

func (inst *instance) takeDraft(draftID string) *acpSession {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	s := inst.drafts[draftID]
	if s != nil {
		delete(inst.drafts, draftID)
	}
	return s
}

func (inst *instance) stop() {
	inst.mu.Lock()
	if inst.closed {
		inst.mu.Unlock()
		return
	}
	inst.closed = true
	inst.status = agents.InstanceStopped
	inst.cancel()
	close(inst.done)

	sessions := make([]*acpSession, 0, len(inst.sessions)+len(inst.drafts))
	for _, s := range inst.sessions {
		sessions = append(sessions, s)
	}
	for _, d := range inst.drafts {
		sessions = append(sessions, d)
	}
	subs := make([]*subscriber, 0, len(inst.subs))
	for s := range inst.subs {
		subs = append(subs, s)
	}
	inst.sessions = make(map[string]*acpSession)
	inst.drafts = make(map[string]*acpSession)
	inst.subs = make(map[*subscriber]struct{})
	inst.mu.Unlock()

	for _, s := range sessions {
		_ = s.close()
	}
	for _, sub := range subs {
		close(sub.in)
	}
}
