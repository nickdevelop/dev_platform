package sessions

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"devplatform/internal/app/database"
	"devplatform/internal/core/agents"
)

// HistoryMessageRepository persists settled session transcript events so
// historical views stay fast and readable even when the backing agent is
// offline or broken. *store.Store implements this interface.
type HistoryMessageRepository interface {
	CountMessages(sessionID string) (int64, error)
	ListMessages(sessionID string) ([]database.AgentSessionMessage, error)
	AppendMessages(sessionID string, rows []database.AgentSessionMessage) error
	ReplaceMessages(sessionID string, rows []database.AgentSessionMessage) error
	DeleteMessages(sessionID string) error
}

type storedHistoryImageMeta struct {
	ID        string `json:"id"`
	Name      string `json:"name,omitempty"`
	MediaType string `json:"mediaType"`
}

func validateHistoryImageID(imageID string) bool {
	if imageID == "" || len(imageID) > 128 {
		return false
	}
	if imageID == "." || imageID == ".." {
		return false
	}
	return !strings.ContainsAny(imageID, "/\\\x00")
}

func (s *Service) historyImagesRoot() string {
	if s == nil || s.dataDir == "" {
		return ""
	}
	return filepath.Join(s.dataDir, "session-history-images")
}

func (s *Service) sessionHistoryImageDir(sessionID string) string {
	root := s.historyImagesRoot()
	if root == "" || sessionID == "" {
		return ""
	}
	return filepath.Join(root, hex.EncodeToString([]byte(sessionID)))
}

func (s *Service) historyImageFilePaths(sessionID, imageID string) (binPath, metaPath string, ok bool) {
	dir := s.sessionHistoryImageDir(sessionID)
	if dir == "" || !validateHistoryImageID(imageID) {
		return "", "", false
	}
	key := hex.EncodeToString([]byte(imageID))
	return filepath.Join(dir, key+".bin"), filepath.Join(dir, key+".meta.json"), true
}

func (s *Service) hasLocalHistoryImage(sessionID, imageID string) bool {
	binPath, metaPath, ok := s.historyImageFilePaths(sessionID, imageID)
	if !ok {
		return false
	}
	if _, err := os.Stat(binPath); err != nil {
		return false
	}
	_, err := os.Stat(metaPath)
	return err == nil
}

func (s *Service) saveLocalHistoryImage(sessionID string, img agents.ImageAttachment) (agents.ImageAttachment, bool) {
	if img.Data == "" || !supportedHistoryImageType(img.MediaType) {
		return img, false
	}
	if s.historyImagesRoot() == "" {
		return img, false
	}
	if img.ID == "" {
		if id, err := s.newID(); err == nil && id != "" {
			img.ID = id
		} else {
			var b [8]byte
			_, _ = rand.Read(b[:])
			img.ID = "img-" + hex.EncodeToString(b[:])
		}
	}
	binPath, metaPath, ok := s.historyImageFilePaths(sessionID, img.ID)
	if !ok {
		return img, false
	}
	decoded, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil {
		return img, false
	}
	if len(decoded) > maxHistoryImageBytes {
		return img, false
	}
	if err := os.MkdirAll(filepath.Dir(binPath), 0o750); err != nil {
		return img, false
	}
	metaBytes, err := json.Marshal(storedHistoryImageMeta{
		ID:        img.ID,
		Name:      img.Name,
		MediaType: img.MediaType,
	})
	if err != nil {
		return img, false
	}
	if err := os.WriteFile(binPath, decoded, 0o640); err != nil {
		return img, false
	}
	if err := os.WriteFile(metaPath, metaBytes, 0o640); err != nil {
		_ = os.Remove(binPath)
		return img, false
	}
	img.Data = ""
	img.URL = ""
	return img, true
}

func (s *Service) readLocalHistoryImage(sessionID, imageID string) (agents.ImageAttachment, bool) {
	binPath, metaPath, ok := s.historyImageFilePaths(sessionID, imageID)
	if !ok {
		return agents.ImageAttachment{}, false
	}
	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		return agents.ImageAttachment{}, false
	}
	var meta storedHistoryImageMeta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return agents.ImageAttachment{}, false
	}
	raw, err := os.ReadFile(binPath)
	if err != nil {
		return agents.ImageAttachment{}, false
	}
	return agents.ImageAttachment{
		ID:        meta.ID,
		Name:      meta.Name,
		MediaType: meta.MediaType,
		Data:      base64.StdEncoding.EncodeToString(raw),
	}, true
}

func (s *Service) deleteSessionHistoryImages(sessionID string) {
	dir := s.sessionHistoryImageDir(sessionID)
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func isPersistableEvent(ev agents.NormalizedEvent) bool {
	switch ev.Type {
	case agents.EventMessage:
		return ev.Message != nil && (ev.Message.Role == "user" || ev.Message.Role == "assistant" || ev.Message.Role == "system")
	case agents.EventThinking:
		return ev.Thinking != nil && ev.Thinking.Text != ""
	case agents.EventToolCall:
		return ev.ToolCall != nil
	case agents.EventToolResult:
		return ev.ToolResult != nil
	case agents.EventError:
		return ev.Error != nil
	default:
		return false
	}
}

func cloneEventForStorage(ev agents.NormalizedEvent) agents.NormalizedEvent {
	out := ev
	out.Replayed = false
	out.Sequence = 0
	if ev.Message != nil {
		msgCopy := *ev.Message
		if len(ev.Message.Images) > 0 {
			msgCopy.Images = make([]agents.ImageAttachment, len(ev.Message.Images))
			copy(msgCopy.Images, ev.Message.Images)
		}
		if ev.Message.Model != nil {
			m := *ev.Message.Model
			msgCopy.Model = &m
		}
		if ev.Message.Usage != nil {
			u := *ev.Message.Usage
			msgCopy.Usage = &u
		}
		out.Message = &msgCopy
	}
	if ev.Thinking != nil {
		tCopy := *ev.Thinking
		out.Thinking = &tCopy
	}
	if ev.ToolCall != nil {
		tcCopy := *ev.ToolCall
		out.ToolCall = &tcCopy
	}
	if ev.ToolResult != nil {
		trCopy := *ev.ToolResult
		out.ToolResult = &trCopy
	}
	if ev.Error != nil {
		errCopy := *ev.Error
		out.Error = &errCopy
	}
	return out
}

func (s *Service) marshalHistoryEvents(sessionID string, events []agents.NormalizedEvent) ([]database.AgentSessionMessage, error) {
	rows := make([]database.AgentSessionMessage, 0, len(events))
	for _, ev := range events {
		if !isPersistableEvent(ev) {
			continue
		}
		stored := cloneEventForStorage(ev)
		if stored.Timestamp.IsZero() {
			stored.Timestamp = s.now()
		}
		role := ""
		if stored.Message != nil {
			role = stored.Message.Role
			for i := range stored.Message.Images {
				img := stored.Message.Images[i]
				if img.Data != "" && supportedHistoryImageType(img.MediaType) {
					if saved, ok := s.saveLocalHistoryImage(sessionID, img); ok {
						img = saved
					} else {
						img.URL = ""
					}
				} else if img.URL != "" {
					// Keep asset path/id URL-free in DB; HistoryPage reconstructs URL per project.
					img.URL = ""
				}
				stored.Message.Images[i] = img
			}
		}
		payload, err := json.Marshal(stored)
		if err != nil {
			return nil, fmt.Errorf("sessions: encode history event: %w", err)
		}
		rows = append(rows, database.AgentSessionMessage{
			SessionID: sessionID,
			EventType: string(stored.Type),
			Role:      role,
			Payload:   string(payload),
			CreatedAt: stored.Timestamp,
		})
	}
	return rows, nil
}

func (s *Service) unmarshalHistoryRows(row database.AgentSession, rows []database.AgentSessionMessage) ([]agents.NormalizedEvent, error) {
	events := make([]agents.NormalizedEvent, 0, len(rows))
	backend := agents.BackendID(row.Backend)
	for _, msgRow := range rows {
		var ev agents.NormalizedEvent
		if err := json.Unmarshal([]byte(msgRow.Payload), &ev); err != nil {
			return nil, fmt.Errorf("sessions: decode history event %d: %w", msgRow.Seq, err)
		}
		ev.InstanceID = row.InstanceID
		ev.SessionID = row.NativeSessionID
		ev.Backend = backend
		ev.Replayed = true
		if ev.Timestamp.IsZero() {
			ev.Timestamp = msgRow.CreatedAt
		}
		if err := ev.Validate(); err != nil {
			return nil, fmt.Errorf("%w: invalid stored event: %w", ErrBackendFailed, err)
		}
		events = append(events, ev)
	}
	return events, nil
}

func (s *Service) hydrateInlineHistoryImages(sessionID string, events []agents.NormalizedEvent) {
	for i := range events {
		msg := events[i].Message
		if msg == nil {
			continue
		}
		for j := range msg.Images {
			img := &msg.Images[j]
			if img.Data == "" && img.ID != "" {
				if loaded, ok := s.readLocalHistoryImage(sessionID, img.ID); ok {
					img.Data = loaded.Data
					if img.MediaType == "" {
						img.MediaType = loaded.MediaType
					}
					if img.Name == "" {
						img.Name = loaded.Name
					}
				}
			}
			img.URL = ""
		}
	}
}

func (s *Service) prepareLazyHistoryImages(projectID uint, sessionID string, events []agents.NormalizedEvent, adapter agents.AgentAdapter) {
	_, hasAdapterImages := adapter.(agents.HistoryImageReader)
	for i := range events {
		msg := events[i].Message
		if msg == nil {
			continue
		}
		for j := range msg.Images {
			img := &msg.Images[j]
			if img.ID == "" || !supportedHistoryImageType(img.MediaType) {
				continue
			}
			if !hasAdapterImages && !s.hasLocalHistoryImage(sessionID, img.ID) && img.Data == "" {
				continue
			}
			if !hasAdapterImages && !s.hasLocalHistoryImage(sessionID, img.ID) {
				// No disk file and no adapter reader -> keep inline so the UI never sees a broken URL.
				continue
			}
			img.URL = fmt.Sprintf(
				"/api/projects/%d/sessions/%s/history/images/%s",
				projectID,
				url.PathEscape(sessionID),
				url.PathEscape(img.ID),
			)
			img.Data = ""
		}
	}
}

func semanticCompactJSON(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var anyVal any
	if err := json.Unmarshal([]byte(trimmed), &anyVal); err != nil {
		return trimmed
	}
	canon, err := json.Marshal(anyVal)
	if err != nil {
		return trimmed
	}
	return string(canon)
}

func eventSemanticKey(ev agents.NormalizedEvent) string {
	switch ev.Type {
	case agents.EventMessage:
		if ev.Message == nil {
			return "msg|"
		}
		return "msg|" + ev.Message.Role + "|" + strconv.Itoa(len(ev.Message.Images)) + "|" + strings.TrimSpace(ev.Message.Text)
	case agents.EventThinking:
		if ev.Thinking == nil {
			return "think|"
		}
		return "think|" + strings.TrimSpace(ev.Thinking.Text)
	case agents.EventToolCall:
		if ev.ToolCall == nil {
			return "tc|"
		}
		return "tc|" + ev.ToolCall.Name + "|" + semanticCompactJSON(ev.ToolCall.Input)
	case agents.EventToolResult:
		if ev.ToolResult == nil {
			return "tr|"
		}
		return "tr|" + strconv.FormatBool(ev.ToolResult.IsError) + "|" + strings.TrimSpace(ev.ToolResult.Output)
	case agents.EventError:
		if ev.Error == nil {
			return "err|"
		}
		return "err|" + ev.Error.Code + "|" + strings.TrimSpace(ev.Error.Message)
	default:
		return string(ev.Type)
	}
}

func filterPersistableEvents(events []agents.NormalizedEvent) []agents.NormalizedEvent {
	out := make([]agents.NormalizedEvent, 0, len(events))
	for _, ev := range events {
		if isPersistableEvent(ev) {
			out = append(out, ev)
		}
	}
	return out
}

// computeReloadDelta compares existing DB events against newly fetched backend
// events using ordered semantic prefix matching. When existing events form an
// exact prefix of incoming, only the trailing new events are appended; otherwise
// a full replacement slice is returned.
func computeReloadDelta(existing, incoming []agents.NormalizedEvent) (appendOnly []agents.NormalizedEvent, replaceAll []agents.NormalizedEvent, replace bool) {
	curr := filterPersistableEvents(existing)
	next := filterPersistableEvents(incoming)
	if len(curr) == 0 {
		return next, nil, false
	}
	if len(next) < len(curr) {
		return nil, next, true
	}
	for i := range curr {
		if eventSemanticKey(curr[i]) != eventSemanticKey(next[i]) {
			return nil, next, true
		}
	}
	if len(next) == len(curr) {
		return nil, nil, false
	}
	return next[len(curr):], nil, false
}

// --- Real-time unified history recorder ---

type pendingUserSend struct {
	token uint64
	event agents.NormalizedEvent
}

type recentUserEcho struct {
	text string
	imgs int
	at   time.Time
}

type recorderSession struct {
	sessionID       string
	projectID       uint
	backend         agents.BackendID
	instanceID      string
	nativeSessionID string

	dbMu sync.Mutex
	mu   sync.Mutex

	pendingSends    []*pendingUserSend
	recentEchoes    []recentUserEcho
	bufferedEvents  []agents.NormalizedEvent
	assistantText   strings.Builder
	assistantHeader *agents.NormalizedEvent
	thinkingText    strings.Builder
	thinkingHeader  *agents.NormalizedEvent
}

// HistoryRecorder buffers streaming agent events per platform session in memory
// and persists settled transcript blocks into HistoryMessageRepository even when
// no frontend client is connected.
type HistoryRecorder struct {
	service   *Service
	nextToken atomic.Uint64

	mu       sync.Mutex
	sessions map[string]*recorderSession
}

func newHistoryRecorder(svc *Service) *HistoryRecorder {
	return &HistoryRecorder{
		service:  svc,
		sessions: make(map[string]*recorderSession),
	}
}

func (r *HistoryRecorder) getOrCreate(meta sessionMeta) *recorderSession {
	if r == nil || meta.sessionID == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rs, ok := r.sessions[meta.sessionID]
	if !ok {
		rs = &recorderSession{
			sessionID:       meta.sessionID,
			projectID:       meta.projectID,
			backend:         meta.backend,
			instanceID:      meta.instanceID,
			nativeSessionID: meta.nativeSessionID,
		}
		r.sessions[meta.sessionID] = rs
		return rs
	}
	rs.mu.Lock()
	if meta.projectID != 0 {
		rs.projectID = meta.projectID
	}
	if meta.backend != "" {
		rs.backend = meta.backend
	}
	if meta.instanceID != "" {
		rs.instanceID = meta.instanceID
	}
	if meta.nativeSessionID != "" {
		rs.nativeSessionID = meta.nativeSessionID
	}
	rs.mu.Unlock()
	return rs
}

func (r *HistoryRecorder) ForgetSession(sessionID string) {
	if r == nil || sessionID == "" {
		return
	}
	r.mu.Lock()
	delete(r.sessions, sessionID)
	r.mu.Unlock()
}

func (r *HistoryRecorder) RebindNativeSession(sessionID, nativeSessionID string) {
	if r == nil || sessionID == "" || nativeSessionID == "" {
		return
	}
	r.mu.Lock()
	rs := r.sessions[sessionID]
	r.mu.Unlock()
	if rs == nil {
		return
	}
	rs.mu.Lock()
	rs.nativeSessionID = nativeSessionID
	rs.mu.Unlock()
}

func (r *HistoryRecorder) enabled() bool {
	return r != nil && r.service != nil && r.service.historyStore != nil
}

// BeginUserSend stages an outgoing user message ahead of adapter.SendMessage so
// any concurrently streaming assistant output waits until SendMessage returns
// and never lands in DB ahead of the prompt that triggered it.
func (r *HistoryRecorder) BeginUserSend(row database.AgentSession, text string, images []agents.ImageAttachment, at time.Time) uint64 {
	if !r.enabled() || row.ID == "" || isCollabRow(row) {
		return 0
	}
	rs := r.getOrCreate(sessionMeta{
		sessionID:       row.ID,
		projectID:       row.ProjectID,
		worktreeID:      row.WorktreeID,
		instanceID:      row.InstanceID,
		backend:         agents.BackendID(row.Backend),
		nativeSessionID: row.NativeSessionID,
	})
	if at.IsZero() {
		at = r.service.now()
	}
	ev := agents.NormalizedEvent{
		InstanceID: row.InstanceID,
		SessionID:  row.NativeSessionID,
		Backend:    agents.BackendID(row.Backend),
		Timestamp:  at,
		Type:       agents.EventMessage,
		Message: &agents.MessagePayload{
			Role:   "user",
			Text:   text,
			Images: append([]agents.ImageAttachment(nil), images...),
			Final:  true,
		},
	}
	token := r.nextToken.Add(1)
	rs.mu.Lock()
	rs.pendingSends = append(rs.pendingSends, &pendingUserSend{
		token: token,
		event: ev,
	})
	rs.mu.Unlock()
	return token
}

// EndUserSend finalizes a staged user prompt after adapter.SendMessage completes.
// On success the prompt (plus any already-buffered settled turn events) is flushed
// to DB in exact order; on failure the aborted prompt is discarded.
func (r *HistoryRecorder) EndUserSend(sessionID string, token uint64, accepted bool, nativeSessionID string) {
	if !r.enabled() || sessionID == "" || token == 0 {
		return
	}
	r.mu.Lock()
	rs := r.sessions[sessionID]
	r.mu.Unlock()
	if rs == nil {
		return
	}

	rs.dbMu.Lock()
	defer rs.dbMu.Unlock()

	var toFlush []agents.NormalizedEvent
	rs.mu.Lock()
	if nativeSessionID != "" {
		rs.nativeSessionID = nativeSessionID
	}
	var matched *pendingUserSend
	kept := rs.pendingSends[:0]
	for _, ps := range rs.pendingSends {
		if ps.token == token && matched == nil {
			matched = ps
			continue
		}
		kept = append(kept, ps)
	}
	rs.pendingSends = kept

	if accepted && matched != nil {
		if matched.event.SessionID == "" && rs.nativeSessionID != "" {
			matched.event.SessionID = rs.nativeSessionID
		}
		rs.rememberEchoLocked(matched.event)
		toFlush = append(toFlush, matched.event)
	}
	if len(rs.pendingSends) == 0 && len(rs.bufferedEvents) > 0 {
		if accepted {
			toFlush = append(toFlush, rs.bufferedEvents...)
		}
		rs.bufferedEvents = nil
	}
	rs.mu.Unlock()

	r.persistBatch(rs.sessionID, toFlush)
}

func (rs *recorderSession) rememberEchoLocked(ev agents.NormalizedEvent) {
	if ev.Message == nil {
		return
	}
	now := ev.Timestamp
	if now.IsZero() {
		now = time.Now().UTC()
	}
	// Prune entries older than 5 minutes.
	cutoff := now.Add(-5 * time.Minute)
	kept := rs.recentEchoes[:0]
	for _, item := range rs.recentEchoes {
		if !item.at.Before(cutoff) {
			kept = append(kept, item)
		}
	}
	rs.recentEchoes = append(kept, recentUserEcho{
		text: strings.TrimSpace(ev.Message.Text),
		imgs: len(ev.Message.Images),
		at:   now,
	})
}

func (rs *recorderSession) consumeStreamUserEchoLocked(ev agents.NormalizedEvent) bool {
	if ev.Message == nil || ev.Message.Role != "user" {
		return false
	}
	wantText := strings.TrimSpace(ev.Message.Text)
	wantImgs := len(ev.Message.Images)
	for _, ps := range rs.pendingSends {
		if ps.event.Message != nil && strings.TrimSpace(ps.event.Message.Text) == wantText {
			return true
		}
	}
	for i, echo := range rs.recentEchoes {
		if echo.text == wantText && (wantImgs == 0 || echo.imgs == wantImgs) {
			rs.recentEchoes = append(rs.recentEchoes[:i], rs.recentEchoes[i+1:]...)
			return true
		}
	}
	return false
}

// RecordEvent ingests one live normalized event observed on an instance stream.
func (r *HistoryRecorder) RecordEvent(meta sessionMeta, ev agents.NormalizedEvent) {
	if !r.enabled() || meta.sessionID == "" || ev.Replayed {
		return
	}
	rs := r.getOrCreate(meta)
	if rs == nil {
		return
	}

	rs.dbMu.Lock()
	defer rs.dbMu.Unlock()

	var toFlush []agents.NormalizedEvent
	rs.mu.Lock()
	settled := rs.ingestLocked(ev)
	if len(settled) > 0 {
		if len(rs.pendingSends) > 0 {
			rs.bufferedEvents = append(rs.bufferedEvents, settled...)
		} else {
			toFlush = settled
		}
	}
	rs.mu.Unlock()

	r.persistBatch(rs.sessionID, toFlush)
}

func (rs *recorderSession) ingestLocked(ev agents.NormalizedEvent) []agents.NormalizedEvent {
	var out []agents.NormalizedEvent

	switch ev.Type {
	case agents.EventMessage:
		if ev.Message == nil {
			return nil
		}
		if ev.Message.Role == "user" {
			if rs.consumeStreamUserEchoLocked(ev) {
				return nil
			}
			out = append(out, ev)
			return out
		}
		if ev.Message.Role != "assistant" && ev.Message.Role != "system" {
			return nil
		}
		if !ev.Message.Final {
			rs.assistantText.WriteString(ev.Message.Text)
			if rs.assistantHeader == nil {
				cp := cloneEventForStorage(ev)
				rs.assistantHeader = &cp
			} else if ev.Message.Model != nil {
				m := *ev.Message.Model
				rs.assistantHeader.Message.Model = &m
			}
			return nil
		}
		finalText := ev.Message.Text
		if finalText == "" {
			finalText = rs.assistantText.String()
		}
		var model *agents.MessageModel
		if ev.Message.Model != nil {
			m := *ev.Message.Model
			model = &m
		} else if rs.assistantHeader != nil && rs.assistantHeader.Message != nil && rs.assistantHeader.Message.Model != nil {
			m := *rs.assistantHeader.Message.Model
			model = &m
		}
		var usage *agents.MessageUsage
		if ev.Message.Usage != nil {
			u := *ev.Message.Usage
			usage = &u
		}
		ts := ev.Timestamp
		if ts.IsZero() && rs.assistantHeader != nil {
			ts = rs.assistantHeader.Timestamp
		}
		rs.assistantText.Reset()
		rs.assistantHeader = nil

		if finalText != "" || len(ev.Message.Images) > 0 {
			settled := cloneEventForStorage(ev)
			settled.Timestamp = ts
			settled.Message = &agents.MessagePayload{
				Role:   ev.Message.Role,
				Text:   finalText,
				Images: append([]agents.ImageAttachment(nil), ev.Message.Images...),
				Final:  true,
				Model:  model,
				Usage:  usage,
			}
			out = append(out, settled)
		}

	case agents.EventThinking:
		if ev.Thinking == nil {
			return nil
		}
		if !ev.Thinking.Final {
			rs.thinkingText.WriteString(ev.Thinking.Text)
			if rs.thinkingHeader == nil {
				cp := cloneEventForStorage(ev)
				rs.thinkingHeader = &cp
			}
			return nil
		}
		finalText := ev.Thinking.Text
		if finalText == "" {
			finalText = rs.thinkingText.String()
		}
		ts := ev.Timestamp
		if ts.IsZero() && rs.thinkingHeader != nil {
			ts = rs.thinkingHeader.Timestamp
		}
		rs.thinkingText.Reset()
		rs.thinkingHeader = nil
		if finalText != "" {
			settled := cloneEventForStorage(ev)
			settled.Timestamp = ts
			settled.Thinking = &agents.ThinkingPayload{
				Text:       finalText,
				Final:      true,
				DurationMs: ev.Thinking.DurationMs,
			}
			out = append(out, settled)
		}

	case agents.EventToolCall, agents.EventToolResult, agents.EventError:
		out = append(out, cloneEventForStorage(ev))

	case agents.EventTurn:
		if ev.Turn != nil && ev.Turn.Phase == agents.TurnEnded {
			out = append(out, rs.drainOpenBlocksLocked(ev.Timestamp)...)
		}
	}

	return out
}

func (rs *recorderSession) drainOpenBlocksLocked(ts time.Time) []agents.NormalizedEvent {
	var out []agents.NormalizedEvent
	if rs.thinkingText.Len() > 0 && rs.thinkingHeader != nil {
		settled := cloneEventForStorage(*rs.thinkingHeader)
		if !ts.IsZero() {
			settled.Timestamp = ts
		}
		settled.Thinking = &agents.ThinkingPayload{
			Text:  rs.thinkingText.String(),
			Final: true,
		}
		out = append(out, settled)
	}
	rs.thinkingText.Reset()
	rs.thinkingHeader = nil

	if rs.assistantText.Len() > 0 && rs.assistantHeader != nil {
		settled := cloneEventForStorage(*rs.assistantHeader)
		if !ts.IsZero() {
			settled.Timestamp = ts
		}
		var model *agents.MessageModel
		if settled.Message != nil && settled.Message.Model != nil {
			m := *settled.Message.Model
			model = &m
		}
		settled.Message = &agents.MessagePayload{
			Role:  "assistant",
			Text:  rs.assistantText.String(),
			Final: true,
			Model: model,
		}
		out = append(out, settled)
	}
	rs.assistantText.Reset()
	rs.assistantHeader = nil
	return out
}

// Close flushes any unclosed streaming assistant/thinking blocks on shutdown.
func (r *HistoryRecorder) Close() {
	if !r.enabled() {
		return
	}
	r.mu.Lock()
	all := make([]*recorderSession, 0, len(r.sessions))
	for _, rs := range r.sessions {
		all = append(all, rs)
	}
	r.mu.Unlock()

	now := r.service.now()
	for _, rs := range all {
		rs.dbMu.Lock()
		rs.mu.Lock()
		flushed := rs.drainOpenBlocksLocked(now)
		rs.mu.Unlock()
		r.persistBatch(rs.sessionID, flushed)
		rs.dbMu.Unlock()
	}
}

func (r *HistoryRecorder) persistBatch(sessionID string, events []agents.NormalizedEvent) {
	if len(events) == 0 || !r.enabled() {
		return
	}
	rows, err := r.service.marshalHistoryEvents(sessionID, events)
	if err != nil || len(rows) == 0 {
		return
	}
	_ = r.service.historyStore.AppendMessages(sessionID, rows)
}
