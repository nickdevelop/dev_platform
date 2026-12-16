package acp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"

	"devplatform/internal/core/agents"
)

func TestConvertElicitationSchemaRoundTrip(t *testing.T) {
	strTitle := "Framework"
	strDesc := "Pick a framework"
	strDef := "vue"
	numTitle := "Timeout"
	numDef := 1.5
	intTitle := "Retries"
	intDef := int64(3)
	boolTitle := "Enable Strict Mode"
	boolDef := true
	arrTitle := "Features"
	optDesc := "Progressive framework"

	req := &acpsdk.CreateElicitationForm{
		Message: "Configure your project",
		Mode:    "form",
		RequestedSchema: acpsdk.ElicitationSchema{
			Required: []string{"framework", "retries"},
			Properties: map[string]acpsdk.ElicitationPropertySchema{
				"framework": {
					String: &acpsdk.ElicitationPropertySchemaString{
						Type:        "string",
						Title:       &strTitle,
						Description: &strDesc,
						Default:     &strDef,
						OneOf: []acpsdk.EnumOption{
							{Const: "vue", Title: "Vue 3", Description: &optDesc},
							{Const: "react", Title: "React"},
						},
					},
				},
				"features": {
					Array: &acpsdk.ElicitationPropertySchemaArray{
						Type:  "array",
						Title: &arrTitle,
						Items: acpsdk.MultiSelectItems{
							String: &acpsdk.MultiSelectItemsString{
								Type: "string",
								Enum: []string{"ts", "router", "pinia"},
							},
						},
						Default: []string{"ts"},
					},
				},
				"timeout": {
					Number: &acpsdk.ElicitationPropertySchemaNumber{
						Type:    "number",
						Title:   &numTitle,
						Default: &numDef,
					},
				},
				"retries": {
					Integer: &acpsdk.ElicitationPropertySchemaInteger{
						Type:    "integer",
						Title:   &intTitle,
						Default: &intDef,
					},
				},
				"strict": {
					Boolean: &acpsdk.ElicitationPropertySchemaBoolean{
						Type:    "boolean",
						Title:   &boolTitle,
						Default: &boolDef,
					},
				},
			},
		},
	}

	form, err := convertElicitationSchemaToForm("frm-1", "sess-1", req)
	if err != nil {
		t.Fatalf("convertElicitationSchemaToForm: %v", err)
	}
	if form.Title != "Configure your project" {
		t.Fatalf("form.Title = %q, want %q", form.Title, "Configure your project")
	}

	var fields []agents.FormField
	if err := json.Unmarshal(form.Fields, &fields); err != nil {
		t.Fatalf("unmarshal fields: %v", err)
	}
	if len(fields) != 5 {
		t.Fatalf("len(fields) = %d, want 5", len(fields))
	}

	byKey := map[string]agents.FormField{}
	for _, f := range fields {
		byKey[f.Key] = f
	}
	if f := byKey["framework"]; f.Type != "string" || !f.Required || len(f.Options) != 2 || f.Options[0].Label != "Vue 3" {
		t.Fatalf("unexpected framework field: %+v", f)
	}
	if f := byKey["features"]; f.Type != "multiselect" || len(f.Options) != 3 {
		t.Fatalf("unexpected features field: %+v", f)
	}
	if f := byKey["timeout"]; f.Type != "number" {
		t.Fatalf("unexpected timeout field: %+v", f)
	}
	if f := byKey["retries"]; f.Type != "integer" || !f.Required {
		t.Fatalf("unexpected retries field: %+v", f)
	}
	if f := byKey["strict"]; f.Type != "boolean" {
		t.Fatalf("unexpected strict field: %+v", f)
	}

	// Missing required field should fail validation
	if _, err := convertFormAnswerToElicitationContent(req.RequestedSchema, map[string]any{
		"framework": "vue",
	}); err == nil {
		t.Fatal("expected error for missing required field 'retries'")
	}

	// Valid answer (including float64 from JSON unmarshaling for integer)
	content, err := convertFormAnswerToElicitationContent(req.RequestedSchema, map[string]any{
		"framework": "vue",
		"features":  []any{"ts", "pinia"},
		"timeout":   2.5,
		"retries":   float64(4),
		"strict":    true,
	})
	if err != nil {
		t.Fatalf("convertFormAnswerToElicitationContent: %v", err)
	}
	if content["framework"].String == nil || *content["framework"].String != "vue" {
		t.Fatalf("unexpected framework content: %+v", content["framework"])
	}
	if content["retries"].Integer == nil || *content["retries"].Integer != 4 {
		t.Fatalf("unexpected retries content: %+v", content["retries"])
	}
	if content["timeout"].Number == nil || *content["timeout"].Number != 2.5 {
		t.Fatalf("unexpected timeout content: %+v", content["timeout"])
	}
	if content["strict"].Boolean == nil || !*content["strict"].Boolean {
		t.Fatalf("unexpected strict content: %+v", content["strict"])
	}
	if content["features"].StringArray == nil || len(*content["features"].StringArray) != 2 {
		t.Fatalf("unexpected features content: %+v", content["features"])
	}
}

func TestDualSharedHostIsolationAndElicitationFlow(t *testing.T) {
	dir := t.TempDir()
	initCaptureDir := t.TempDir()

	exe := writeFakeACPBinary(t, `python3 -c '
import sys, json, os

cap_dir = "`+initCaptureDir+`"
idx = 0
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        caps = req.get("params", {}).get("clientCapabilities", {})
        has_elicit = "elicitation" in caps and caps["elicitation"] is not None
        tag = "interactive" if has_elicit else "headless"
        with open(os.path.join(cap_dir, tag + ".json"), "w") as f:
            json.dump(caps, f)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":True}}}), flush=True)
    elif m == "session/new":
        idx += 1
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"sessionId":"sess-" + str(idx)}}), flush=True)
    elif m == "session/prompt":
        sid = req["params"]["sessionId"]
        # Trigger elicitation/create back to client
        elicit_req = {
            "jsonrpc": "2.0",
            "id": 999,
            "method": "elicitation/create",
            "params": {
                "mode": "form",
                "sessionId": sid,
                "message": "Need target branch",
                "requestedSchema": {
                    "type": "object",
                    "required": ["branch"],
                    "properties": {
                        "branch": {"type": "string", "title": "Branch"}
                    }
                }
            }
        }
        print(json.dumps(elicit_req), flush=True)
        resp_line = sys.stdin.readline()
        resp = json.loads(resp_line)
        action = resp.get("result", {}).get("action", "")
        print(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":sid,"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"action=" + action}}}}), flush=True)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)

	adapter := newTestACPAdapter(t, exe, nil)
	defer func() { _ = adapter.Close(context.Background()) }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: dir})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	stream, err := adapter.Subscribe(ctx, inst.ID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	// 1. Headless session (FormPolicyDisabled) -> should initialize headlessHost without elicitation capability
	headlessRef, err := adapter.CreateSession(ctx, inst.ID, agents.CreateSessionOptions{Title: "headless"})
	if err != nil {
		t.Fatalf("CreateSession headless: %v", err)
	}
	if err := adapter.SendMessage(ctx, *headlessRef, agents.SendMessageRequest{
		Text:       "hello headless",
		FormPolicy: agents.FormPolicyDisabled,
	}); err != nil {
		t.Fatalf("SendMessage headless: %v", err)
	}

	// Wait for headless turn end (headlessHost rejects/cancels elicitation if ever sent)
	for {
		ev := <-stream
		if ev.Type == agents.EventTurn && ev.Turn != nil && ev.Turn.Phase == agents.TurnEnded {
			break
		}
	}

	// 2. Interactive session (FormPolicyInteractive) -> should initialize interactiveHost with elicitation.form
	interRef, err := adapter.CreateSession(ctx, inst.ID, agents.CreateSessionOptions{Title: "interactive"})
	if err != nil {
		t.Fatalf("CreateSession interactive: %v", err)
	}
	if err := adapter.SendMessage(ctx, *interRef, agents.SendMessageRequest{
		Text:       "hello interactive",
		FormPolicy: agents.FormPolicyInteractive,
	}); err != nil {
		t.Fatalf("SendMessage interactive: %v", err)
	}

	var formID string
	for formID == "" {
		ev := <-stream
		if ev.Type == agents.EventInteraction && ev.Interaction != nil &&
			ev.Interaction.Kind == agents.InteractionForm &&
			ev.Interaction.Phase == agents.InteractionRequested &&
			ev.Interaction.Form != nil {
			formID = ev.Interaction.ID
		}
	}

	forms, err := adapter.ListForms(ctx, *interRef)
	if err != nil || len(forms) != 1 || forms[0].ID != formID {
		t.Fatalf("ListForms = (%+v, %v), want 1 form %q", forms, err, formID)
	}

	// Reply with accept
	if err := adapter.ReplyForm(ctx, *interRef, formID, map[string]any{"branch": "main"}, agents.FormActionAccept); err != nil {
		t.Fatalf("ReplyForm accept: %v", err)
	}

	// Second reply must fail with ErrReplyExpired
	if err := adapter.ReplyForm(ctx, *interRef, formID, map[string]any{"branch": "main"}, agents.FormActionAccept); !errors.Is(err, agents.ErrReplyExpired) {
		t.Fatalf("second ReplyForm = %v, want ErrReplyExpired", err)
	}

	var sawResolved, sawAcceptText, sawTurnEnd bool
	for !(sawResolved && sawAcceptText && sawTurnEnd) {
		ev := <-stream
		if ev.Type == agents.EventInteraction && ev.Interaction != nil &&
			ev.Interaction.Kind == agents.InteractionForm &&
			ev.Interaction.Phase == agents.InteractionResolved {
			sawResolved = true
		}
		if ev.Type == agents.EventMessage && ev.Message != nil && ev.Message.Final && ev.Message.Text == "action=accept" {
			sawAcceptText = true
		}
		if ev.Type == agents.EventTurn && ev.Turn != nil && ev.Turn.Phase == agents.TurnEnded {
			sawTurnEnd = true
		}
	}

	// Verify both initialize captures exist and are strictly isolated
	headlessBytes, err := os.ReadFile(filepath.Join(initCaptureDir, "headless.json"))
	if err != nil {
		t.Fatalf("headless.json not captured: %v", err)
	}
	var headlessCaps map[string]any
	if err := json.Unmarshal(headlessBytes, &headlessCaps); err != nil {
		t.Fatalf("unmarshal headless caps: %v", err)
	}
	if headlessCaps["elicitation"] != nil {
		t.Fatalf("headless caps must not declare elicitation: %s", string(headlessBytes))
	}
	interBytes, err := os.ReadFile(filepath.Join(initCaptureDir, "interactive.json"))
	if err != nil {
		t.Fatalf("interactive.json not captured: %v", err)
	}
	var interCaps map[string]any
	if err := json.Unmarshal(interBytes, &interCaps); err != nil || interCaps["elicitation"] == nil {
		t.Fatalf("interactive caps missing elicitation: %s", string(interBytes))
	}
}

func TestElicitationCancelAndInterruptCleanup(t *testing.T) {
	inst := newInstance(agents.BackendOpenCodeV2, "inst-1", t.TempDir(), time.Now)
	defer inst.stop()

	host := newSharedHost(hostHooks{
		backend:           agents.BackendOpenCodeV2,
		enableElicitation: true,
	})
	sess := newACPSession(inst, host, "sess-1", "", PermissionModeConfirm, time.Now, sessionHooks{})
	inst.setSession("sess-1", sess)

	sub := newSubscriber()
	if err := inst.addSubscriber(sub); err != nil {
		t.Fatalf("addSubscriber: %v", err)
	}

	req := &acpsdk.CreateElicitationForm{
		Message: "Confirm?",
		Mode:    "form",
		RequestedSchema: acpsdk.ElicitationSchema{
			Properties: map[string]acpsdk.ElicitationPropertySchema{
				"ok": {Boolean: &acpsdk.ElicitationPropertySchemaBoolean{Type: "boolean"}},
			},
		},
	}

	respCh := make(chan acpsdk.CreateElicitationResponse, 1)
	go func() {
		resp, _ := sess.handleElicitationCreate(context.Background(), req)
		respCh <- resp
	}()

	var formID string
	select {
	case ev := <-sub.in:
		if ev.Interaction == nil || ev.Interaction.Form == nil {
			t.Fatalf("expected InteractionRequested form event, got %+v", ev)
		}
		formID = ev.Interaction.ID
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for InteractionRequested")
	}

	// Cancel via replyForm
	if err := sess.replyForm(formID, nil, agents.FormActionCancel); err != nil {
		t.Fatalf("replyForm cancel: %v", err)
	}
	select {
	case resp := <-respCh:
		if resp.Cancel == nil || resp.Cancel.Action != "cancel" {
			t.Fatalf("expected cancel response, got %+v", resp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cancel response")
	}

	// Now test closeLocalOnly cleanup
	go func() {
		resp, _ := sess.handleElicitationCreate(context.Background(), req)
		respCh <- resp
	}()

	// Wait for second InteractionRequested (drain prior InteractionResolved first)
	for {
		select {
		case ev := <-sub.in:
			if ev.Interaction != nil && ev.Interaction.Phase == agents.InteractionRequested {
				goto requested2
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for second InteractionRequested")
		}
	}
requested2:
	sess.closeLocalOnly()
	select {
	case resp := <-respCh:
		if resp.Cancel == nil || resp.Cancel.Action != "cancel" {
			t.Fatalf("expected cancel response on close, got %+v", resp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for close cancel response")
	}
}

func TestNormalizerAndReplayToolCallUpdateRawInput(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC) }
	norm := NewEventNormalizer(agents.BackendOpenCodeV2, "inst-1", "sess-1", now, nil)
	norm.StartTurn("turn-1")

	qName := "question"
	evs1 := norm.NormalizeUpdate(acpsdk.SessionUpdate{
		ToolCall: &acpsdk.SessionUpdateToolCall{
			ToolCallId: "call-1",
			Name:       &qName,
			RawInput:   json.RawMessage(`{}`),
		},
	})
	if len(evs1) != 1 || evs1[0].Type != agents.EventToolCall {
		t.Fatalf("expected initial ToolCall event, got %+v", evs1)
	}

	// In-progress ToolCallUpdate arrives with populated RawInput
	evs2 := norm.NormalizeUpdate(acpsdk.SessionUpdate{
		ToolCallUpdate: &acpsdk.SessionToolCallUpdate{
			ToolCallId: "call-1",
			Status:     acpsdk.PatchSet(acpsdk.ToolCallStatusInProgress),
			RawInput:   acpsdk.PatchSet(json.RawMessage(`{"questions":[{"question":"Which DB?"}]}`)),
		},
	})
	if len(evs2) != 1 || evs2[0].Type != agents.EventToolCall || string(evs2[0].ToolCall.Input) != `{"questions":[{"question":"Which DB?"}]}` {
		t.Fatalf("expected updated ToolCall event with RawInput, got %+v", evs2)
	}

	// ReplayCollector should patch the original ToolCall in-place
	rc := NewReplayCollector(agents.BackendOpenCodeV2, "inst-1", "sess-1", now)
	rc.Collect(acpsdk.SessionUpdate{
		ToolCall: &acpsdk.SessionUpdateToolCall{
			ToolCallId: "call-1",
			Name:       &qName,
			RawInput:   json.RawMessage(`{}`),
		},
	})
	rc.Collect(acpsdk.SessionUpdate{
		ToolCallUpdate: &acpsdk.SessionToolCallUpdate{
			ToolCallId: "call-1",
			Status:     acpsdk.PatchSet(acpsdk.ToolCallStatusCompleted),
			RawInput:   acpsdk.PatchSet(json.RawMessage(`{"questions":[{"question":"Which DB?"}]}`)),
			RawOutput:  acpsdk.PatchSet(json.RawMessage(`{"answer":"PostgreSQL"}`)),
		},
	})
	replayed := rc.Finish()
	if len(replayed) != 2 {
		t.Fatalf("len(replayed) = %d, want 2", len(replayed))
	}
	if string(replayed[0].ToolCall.Input) != `{"questions":[{"question":"Which DB?"}]}` {
		t.Fatalf("replayed ToolCall.Input = %s", string(replayed[0].ToolCall.Input))
	}
	if replayed[1].Type != agents.EventToolResult || replayed[1].ToolResult.Output != `{"answer":"PostgreSQL"}` {
		t.Fatalf("replayed ToolResult = %+v", replayed[1])
	}
}

func TestMergeAndSplitCustomCompanionFields(t *testing.T) {
	q0Title := "Runtime"
	q0Other := "Runtime (other)"
	q1Title := "Features"
	q1Other := "Features (other)"
	otherDesc := "Type your own answer"

	req := &acpsdk.CreateElicitationForm{
		Message: "Project Setup",
		Mode:    "form",
		RequestedSchema: acpsdk.ElicitationSchema{
			Properties: map[string]acpsdk.ElicitationPropertySchema{
				"q0": {
					String: &acpsdk.ElicitationPropertySchemaString{
						Type:  "string",
						Title: &q0Title,
						OneOf: []acpsdk.EnumOption{
							{Const: "bun", Title: "Bun"},
							{Const: "node", Title: "Node.js"},
						},
					},
				},
				"q0_custom": {
					String: &acpsdk.ElicitationPropertySchemaString{
						Type:        "string",
						Title:       &q0Other,
						Description: &otherDesc,
					},
				},
				"q1": {
					Array: &acpsdk.ElicitationPropertySchemaArray{
						Type:  "array",
						Title: &q1Title,
						Items: acpsdk.MultiSelectItems{
							Titled: &acpsdk.TitledMultiSelectItems{
								AnyOf: []acpsdk.EnumOption{
									{Const: "fast", Title: "Fast"},
									{Const: "typed", Title: "Typed"},
								},
							},
						},
					},
				},
				"q1_custom": {
					String: &acpsdk.ElicitationPropertySchemaString{
						Type:        "string",
						Title:       &q1Other,
						Description: &otherDesc,
					},
				},
			},
		},
	}

	form, err := convertElicitationSchemaToForm("frm-merge", "sess-1", req)
	if err != nil {
		t.Fatalf("convertElicitationSchemaToForm: %v", err)
	}
	var fields []agents.FormField
	if err := json.Unmarshal(form.Fields, &fields); err != nil {
		t.Fatalf("unmarshal fields: %v", err)
	}
	if len(fields) != 2 {
		t.Fatalf("len(fields) = %d, want 2 (merged _custom pairs): %+v", len(fields), fields)
	}
	if fields[0].Key != "q0" || !fields[0].Custom || fields[0].Type != "string" {
		t.Fatalf("unexpected q0 field: %+v", fields[0])
	}
	if fields[1].Key != "q1" || !fields[1].Custom || fields[1].Type != "multiselect" {
		t.Fatalf("unexpected q1 field: %+v", fields[1])
	}

	// Case 1: User picked a preset option for q0, and both preset + custom for q1.
	content1, err := convertFormAnswerToElicitationContent(req.RequestedSchema, map[string]any{
		"q0": "bun",
		"q1": []any{"fast", "small footprint"},
	})
	if err != nil {
		t.Fatalf("convertFormAnswerToElicitationContent case 1: %v", err)
	}
	if content1["q0"].String == nil || *content1["q0"].String != "bun" {
		t.Fatalf("q0 = %+v, want bun", content1["q0"])
	}
	if _, exists := content1["q0_custom"]; exists {
		t.Fatalf("q0_custom should not be set when preset option chosen")
	}
	if content1["q1"].StringArray == nil || len(*content1["q1"].StringArray) != 1 || (*content1["q1"].StringArray)[0] != "fast" {
		t.Fatalf("q1 = %+v, want [fast]", content1["q1"])
	}
	if content1["q1_custom"].String == nil || *content1["q1_custom"].String != "small footprint" {
		t.Fatalf("q1_custom = %+v, want 'small footprint'", content1["q1_custom"])
	}

	// Case 2: User entered a custom string for q0 (not in preset options).
	content2, err := convertFormAnswerToElicitationContent(req.RequestedSchema, map[string]any{
		"q0": "deno",
	})
	if err != nil {
		t.Fatalf("convertFormAnswerToElicitationContent case 2: %v", err)
	}
	if _, exists := content2["q0"]; exists {
		t.Fatalf("q0 should not be set when custom answer entered")
	}
	if content2["q0_custom"].String == nil || *content2["q0_custom"].String != "deno" {
		t.Fatalf("q0_custom = %+v, want deno", content2["q0_custom"])
	}
}
