package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type stubKnowledgeReader struct {
	docs map[string]string
	err  error
	calls int
}

func (r *stubKnowledgeReader) ReadDocContent(kbSlug, docPath string) (string, string, error) {
	r.calls++
	if r.err != nil {
		return "", "", r.err
	}
	content, ok := r.docs[kbSlug+"/"+docPath]
	if !ok {
		return "", "", errors.New("not found")
	}
	return docPath, content, nil
}

func TestKnowledgeInjectionFreezeAndFallback(t *testing.T) {
	var seenRequests []CompletionRequest
	completer := &fakeCompleter{
		stream: func(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
			seenRequests = append(seenRequests, req)
			return onDelta(CompletionDelta{Text: "ok"})
		},
	}

	reader := &stubKnowledgeReader{
		docs: map[string]string{
			"inbox/spec.md": "# API Spec\nVersion 1",
		},
	}
	service, repo, _ := testService(t, completer, WithKnowledgeReader(reader))

	userInput := "请总结这篇文档\n\n---\n\n<knowledge_doc kb=\"inbox\" path=\"spec.md\" title=\"收集箱 / spec.md\" />"
	created, err := service.Create(context.Background(), CreateInput{
		ModelID: 1,
		Text:    userInput,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitIdle(t, repo, created.ID)

	if len(seenRequests) != 1 {
		t.Fatalf("expected 1 completion request, got %d", len(seenRequests))
	}
	firstUserMsg := seenRequests[0].Messages[0]
	if !strings.Contains(firstUserMsg.Text, "# API Spec\nVersion 1") {
		t.Fatalf("expected injected doc body in LLM request, got %q", firstUserMsg.Text)
	}

	// Stored Text (display) must remain the clean self-closing tag.
	msgs, err := repo.ListMessages(created.ID)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if msgs[0].Text != userInput {
		t.Fatalf("expected stored display Text unchanged, got %q", msgs[0].Text)
	}
	if msgs[0].LLMContent == "" {
		t.Fatalf("expected LLMContent to be populated for knowledge-referenced message")
	}

	// Mutate the doc on disk and send turn 2: turn 1 history must stay frozen (no re-read!).
	reader.docs["inbox/spec.md"] = "# API Spec\nVersion 2 (MUTATED)"
	callsBeforeTurn2 := reader.calls
	if _, err := service.Send(context.Background(), created.ID, SendInput{Text: "继续补充"}); err != nil {
		t.Fatalf("Send turn 2: %v", err)
	}
	waitIdle(t, repo, created.ID)

	if reader.calls != callsBeforeTurn2 {
		t.Fatalf("expected no knowledge re-reads on turn 2 without tags, got %d -> %d", callsBeforeTurn2, reader.calls)
	}
	if len(seenRequests) != 2 {
		t.Fatalf("expected 2 completion requests, got %d", len(seenRequests))
	}
	turn2FirstMsg := seenRequests[1].Messages[0]
	if !strings.Contains(turn2FirstMsg.Text, "Version 1") || strings.Contains(turn2FirstMsg.Text, "MUTATED") {
		t.Fatalf("expected turn 2 to reuse frozen turn 1 snapshot, got %q", turn2FirstMsg.Text)
	}

	// Turn 2 user message had no knowledge tag, so LLMContent must remain empty.
	msgs, err = repo.ListMessages(created.ID)
	if err != nil {
		t.Fatalf("ListMessages 2: %v", err)
	}
	if msgs[2].LLMContent != "" {
		t.Fatalf("expected empty LLMContent for plain message, got %q", msgs[2].LLMContent)
	}
}

func TestResolveKnowledgeContextDedupErrorAndTruncation(t *testing.T) {
	oversized := strings.Repeat("字", maxKnowledgeDocRunes+50)
	reader := &stubKnowledgeReader{
		docs: map[string]string{
			"kb1/big.md": oversized,
		},
	}
	service, _, _ := testService(t, &fakeCompleter{}, WithKnowledgeReader(reader))

	input := strings.Join([]string{
		"看下这两个文档",
		"---",
		`<knowledge_doc kb="kb1" path="big.md" title="KB1 / big.md" />`,
		`<knowledge_doc kb="kb1" path="big.md" title="KB1 / big.md" />`,
		`<knowledge_doc kb="kb1" path="missing.md" title="KB1 / missing.md" />`,
	}, "\n")

	resolved := service.resolveKnowledgeContext(input)
	if reader.calls != 2 {
		t.Fatalf("expected 2 reader calls (deduped big.md + missing.md), got %d", reader.calls)
	}
	if !strings.Contains(resolved, "...[内容过长已截断]") {
		t.Fatalf("expected truncation notice in resolved content")
	}
	if !strings.Contains(resolved, `unavailable="true">读取知识库文档失败: not found</knowledge_doc>`) {
		t.Fatalf("expected unavailable fallback tag, got %q", resolved)
	}
}
