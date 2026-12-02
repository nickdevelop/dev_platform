package agents

// DeliveryGate is the single admission rule for normalized events. Adapters
// run every event they produce through it at normalization time:
//   - Assistant/user messages, interactions, turn boundaries, lifecycle, and errors pass through.
//   - Thinking events pass ONLY once settled (Final == true), eliminating typewriter streaming noise.
//   - Tool calls and tool results pass through for collapsible statistical summaries;
//     AdmitAll additionally bounds large tool output strings via BoundForDelivery.
//   - Unclassified EventUnknown payloads are dropped.
type DeliveryGate struct {
	questionCallIDs map[string]struct{}
}

// NewDeliveryGate returns a gate for normalized stream admission.
func NewDeliveryGate() *DeliveryGate {
	return &DeliveryGate{questionCallIDs: make(map[string]struct{})}
}

// Admit reports whether ev belongs to the deliverable stream.
func (g *DeliveryGate) Admit(ev NormalizedEvent) bool {
	switch ev.Type {
	case EventMessage, EventInteraction, EventLifecycle, EventError:
		return true
	case EventTurn:
		if ev.Turn != nil && ev.Turn.Phase == TurnEnded {
			g.questionCallIDs = make(map[string]struct{})
		}
		return true
	case EventThinking:
		return ev.Thinking != nil && ev.Thinking.Final
	case EventToolCall:
		if ev.ToolCall == nil {
			return false
		}
		if IsQuestionTool(ev.ToolCall.Name) && ev.ToolCall.CallID != "" {
			g.questionCallIDs[ev.ToolCall.CallID] = struct{}{}
		}
		return true
	case EventToolResult:
		return ev.ToolResult != nil
	default:
		return false
	}
}

// BoundForDelivery returns a copy of ev with oversized tool outputs truncated to
// MaxToolOutputSummaryBytes so replay and SSE buffers remain bounded.
func BoundForDelivery(ev NormalizedEvent) NormalizedEvent {
	if ev.Type != EventToolResult || ev.ToolResult == nil || len(ev.ToolResult.Output) <= MaxToolOutputSummaryBytes {
		return ev
	}
	copied := *ev.ToolResult
	const suffix = "\n…(输出已截断)"
	keep := MaxToolOutputSummaryBytes - len(suffix)
	if keep < 0 {
		keep = 0
	}
	copied.Output = copied.Output[:keep] + suffix
	ev.ToolResult = &copied
	return ev
}

// AdmitAll returns the admitted subset of events, preserving order and bounding oversized tool outputs.
func (g *DeliveryGate) AdmitAll(events []NormalizedEvent) []NormalizedEvent {
	out := make([]NormalizedEvent, 0, len(events))
	for _, ev := range events {
		if g.Admit(ev) {
			out = append(out, BoundForDelivery(ev))
		}
	}
	return out
}
