package chat

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// maxKnowledgeDocRunes caps a single injected knowledge document so one large
	// file does not crowd out the conversation history.
	maxKnowledgeDocRunes = 30_000
	// maxTotalKnowledgeRunes caps total injected knowledge content per user message.
	maxTotalKnowledgeRunes = 60_000
)

// KnowledgeDocReader reads a knowledge base Markdown document by slug and relative path.
type KnowledgeDocReader interface {
	ReadDocContent(kbSlug, docPath string) (title string, content string, err error)
}

// WithKnowledgeReader injects a knowledge document reader used to expand
// <knowledge_doc ... /> tags into model-facing context on message creation.
func WithKnowledgeReader(reader KnowledgeDocReader) Option {
	return func(s *Service) {
		s.knowledgeReader = reader
	}
}

var knowledgeDocSelfClosingRe = regexp.MustCompile(
	`<knowledge_doc\s+kb="([^"]*)"\s+path="([^"]*)"\s+title="([^"]*)"\s*/>`,
)

func decodeXMLAttr(value string) string {
	r := strings.NewReplacer(
		"&quot;", `"`,
		"&lt;", "<",
		"&gt;", ">",
		"&amp;", "&",
	)
	return r.Replace(value)
}

func encodeXMLAttr(value string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		`"`, "&quot;",
		"<", "&lt;",
		">", "&gt;",
		"\r", " ",
		"\n", " ",
		"\t", " ",
	)
	return r.Replace(value)
}

func truncateRunes(text string, limit int) (string, bool) {
	if limit <= 0 || utf8.RuneCountInString(text) <= limit {
		return text, false
	}
	runes := []rune(text)
	return string(runes[:limit]), true
}

// resolveKnowledgeContext expands <knowledge_doc kb="..." path="..." title="..." />
// self-closing tags into full document blocks for LLM consumption.
// Returns "" when no knowledge tags are present or no reader is configured, so
// ordinary messages do not duplicate Content into LLMContent.
func (s *Service) resolveKnowledgeContext(text string) string {
	if s.knowledgeReader == nil || !strings.Contains(text, "<knowledge_doc") {
		return ""
	}
	matches := knowledgeDocSelfClosingRe.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return ""
	}

	var out strings.Builder
	lastEnd := 0
	seen := make(map[string]bool, len(matches))
	remainingBudget := maxTotalKnowledgeRunes

	for _, loc := range matches {
		matchStart, matchEnd := loc[0], loc[1]
		out.WriteString(text[lastEnd:matchStart])
		lastEnd = matchEnd

		rawKB := text[loc[2]:loc[3]]
		rawPath := text[loc[4]:loc[5]]
		rawTitle := text[loc[6]:loc[7]]

		kb := strings.TrimSpace(decodeXMLAttr(rawKB))
		docPath := strings.TrimSpace(decodeXMLAttr(rawPath))
		title := strings.TrimSpace(decodeXMLAttr(rawTitle))

		key := kb + "\x00" + docPath
		if seen[key] {
			continue
		}
		seen[key] = true

		safeKB := encodeXMLAttr(kb)
		safePath := encodeXMLAttr(docPath)

		docTitle, content, err := s.knowledgeReader.ReadDocContent(kb, docPath)
		if err != nil {
			safeTitle := encodeXMLAttr(title)
			out.WriteString(fmt.Sprintf(
				`<knowledge_doc kb="%s" path="%s" title="%s" unavailable="true">读取知识库文档失败: %s</knowledge_doc>`,
				safeKB, safePath, safeTitle, err.Error(),
			))
			continue
		}

		if title == "" {
			title = strings.TrimSpace(docTitle)
		}
		safeTitle := encodeXMLAttr(title)

		trimmed := strings.TrimSpace(content)
		if remainingBudget <= 0 {
			out.WriteString(fmt.Sprintf(
				`<knowledge_doc kb="%s" path="%s" title="%s" truncated="true">[已达到本轮知识库注入字数上限，未展开正文]</knowledge_doc>`,
				safeKB, safePath, safeTitle,
			))
			continue
		}

		docLimit := maxKnowledgeDocRunes
		if remainingBudget < docLimit {
			docLimit = remainingBudget
		}
		body, truncated := truncateRunes(trimmed, docLimit)
		remainingBudget -= utf8.RuneCountInString(body)
		if truncated {
			body += "\n\n...[内容过长已截断]"
		}

		out.WriteString(fmt.Sprintf(
			"<knowledge_doc kb=\"%s\" path=\"%s\" title=\"%s\">\n%s\n</knowledge_doc>",
			safeKB, safePath, safeTitle, body,
		))
	}
	out.WriteString(text[lastEnd:])

	resolved := strings.TrimSpace(out.String())
	if resolved == strings.TrimSpace(text) {
		return ""
	}
	return resolved
}
