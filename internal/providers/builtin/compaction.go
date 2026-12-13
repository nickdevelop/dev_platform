package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"devplatform/internal/core/agents"
	"devplatform/internal/providers/builtin/tools"
)

const (
	defaultContextWindowTokens = 128000
	compactionTriggerNumerator = 3
	compactionTriggerDenominator = 4 // 75% of context window
	compactionKeepFraction       = 4 // keep ~25% of context window verbatim
	maxOverflowCompactionRetries = 2
)

const compactionSystemPrompt = `你是对话上下文压缩助手。请将给定的历史编码对话提炼为结构化、高信息密度的交接摘要，以便后续推理无缝衔接。
请严格包含以下四部分（若某部分无内容可简写"无"）：
1. **核心目标与约束**：用户最初要求、技术约束与验收标准。
2. **已完成工作与关键决策**：已确认的事实、采用的实现方案及原因。
3. **当前状态与遗留问题**：正在处理的问题、遇到的报错或未完成事项。
4. **下一步行动**：紧接着应该做什么。

要求：保留关键文件路径、函数/符号名、命令和报错关键词；不要编造未发生的操作。`

func contextWindowFor(endpoint ModelEndpoint) int {
	if endpoint.ContextWindow > 0 {
		return endpoint.ContextWindow
	}
	return defaultContextWindowTokens
}

func estimateMessagesTokens(messages []chatMessage) int {
	totalChars := 0
	for _, m := range messages {
		totalChars += len(m.Content) + 24
		for _, tc := range m.ToolCalls {
			totalChars += len(tc.Function.Name) + len(tc.Function.Arguments) + 24
		}
	}
	return totalChars/3 + 1
}

func estimateRecordTokens(r TranscriptRecord) int {
	return (len(r.Content)+len(r.Payload))/3 + 16
}

func shouldCompactProactively(messages []chatMessage, endpoint ModelEndpoint) bool {
	window := contextWindowFor(endpoint)
	threshold := window * compactionTriggerNumerator / compactionTriggerDenominator
	return estimateMessagesTokens(messages) >= threshold
}

func isContextOverflowError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	patterns := []string{
		"context_length_exceeded",
		"maximum context length",
		"too many tokens",
		"token limit",
		"prompt is too long",
		"exceeds the maximum",
		"context window",
	}
	for _, p := range patterns {
		if strings.Contains(msg, p) {
			return true
		}
	}
	return false
}

// selectCompactionSplit finds a safe TranscriptUser boundary in records (after any
// prior compaction checkpoint) so that at least keepTokens of recent turns remain
// intact and tool_call/tool_result pairs are never split.
func selectCompactionSplit(records []TranscriptRecord, keepTokens int, force bool) (prior *compactionRecord, toSummarize []TranscriptRecord, keepFromSeq int, ok bool) {
	startIdx := 0
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Kind == TranscriptCompaction {
			var prev compactionRecord
			if json.Unmarshal(records[i].Payload, &prev) == nil {
				prior = &prev
			}
			startIdx = i + 1
			break
		}
	}

	active := records[startIdx:]
	if len(active) < 2 {
		return nil, nil, 0, false
	}

	// Find all user message indices that can serve as clean turn boundaries.
	var userIndices []int
	for i, r := range active {
		if r.Kind == TranscriptUser {
			userIndices = append(userIndices, i)
		}
	}
	if len(userIndices) < 2 {
		return nil, nil, 0, false
	}

	// Walk backwards from the latest user turn, accumulating tokens until keepTokens is reached.
	accumulated := 0
	splitIdx := 0
	boundaryPos := len(userIndices) - 1
	for i := len(active) - 1; i >= 0; i-- {
		accumulated += estimateRecordTokens(active[i])
		if boundaryPos >= 0 && i == userIndices[boundaryPos] {
			if accumulated >= keepTokens && i > 0 {
				splitIdx = i
				break
			}
			boundaryPos--
		}
	}

	// On passive overflow recovery, even if total history is smaller than keepTokens
	// (e.g. unknown small context window), still summarize everything before the latest user turn.
	if splitIdx <= 0 && force {
		splitIdx = userIndices[len(userIndices)-1]
	}
	if splitIdx <= 0 {
		return nil, nil, 0, false
	}
	return prior, active[:splitIdx], active[splitIdx].Seq, true
}

func extractTrackedFiles(prior *compactionRecord, records []TranscriptRecord) (readFiles []string, modifiedFiles []string) {
	readSet := make(map[string]struct{})
	modSet := make(map[string]struct{})
	if prior != nil {
		for _, f := range prior.ReadFiles {
			if f != "" {
				readSet[f] = struct{}{}
			}
		}
		for _, f := range prior.ModifiedFiles {
			if f != "" {
				modSet[f] = struct{}{}
			}
		}
	}

	for _, r := range records {
		if r.Kind != TranscriptToolCall {
			continue
		}
		var call toolCallRecord
		if err := json.Unmarshal(r.Payload, &call); err != nil {
			continue
		}
		var args struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal(call.Input, &args)
		p := strings.TrimSpace(args.Path)
		if p == "" {
			continue
		}
		switch call.Name {
		case tools.ToolRead, "read_file":
			readSet[p] = struct{}{}
		case tools.ToolWrite, tools.ToolEdit, "write_file", "edit_file":
			modSet[p] = struct{}{}
		}
	}

	readFiles = sortedSetKeys(readSet)
	modifiedFiles = sortedSetKeys(modSet)
	return readFiles, modifiedFiles
}

func sortedSetKeys(m map[string]struct{}) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func serializeRecordsForSummary(prior *compactionRecord, records []TranscriptRecord) string {
	var sb strings.Builder
	if prior != nil && strings.TrimSpace(prior.Summary) != "" {
		sb.WriteString("[此前已有摘要]\n")
		sb.WriteString(prior.Summary)
		sb.WriteString("\n\n")
	}
	for _, r := range records {
		switch r.Kind {
		case TranscriptUser:
			sb.WriteString("User: ")
			sb.WriteString(r.Content)
			sb.WriteString("\n")
		case TranscriptAssistant:
			sb.WriteString("Assistant: ")
			sb.WriteString(r.Content)
			sb.WriteString("\n")
		case TranscriptToolCall:
			var call toolCallRecord
			if json.Unmarshal(r.Payload, &call) == nil {
				sb.WriteString(fmt.Sprintf("ToolCall(%s): %s\n", call.Name, string(call.Input)))
			}
		case TranscriptToolResult:
			var res toolResultRecord
			if json.Unmarshal(r.Payload, &res) == nil {
				out := res.Output
				if len(out) > 1000 {
					out = out[:1000] + "...[truncated]"
				}
				sb.WriteString(fmt.Sprintf("ToolResult(err=%v): %s\n", res.IsError, out))
			}
		case TranscriptError:
			sb.WriteString("Error: ")
			sb.WriteString(r.Content)
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

func formatCompactionSummaryMessage(c compactionRecord) string {
	var sb strings.Builder
	sb.WriteString("[会话历史压缩摘要]\n")
	sb.WriteString(strings.TrimSpace(c.Summary))
	if len(c.ReadFiles) > 0 {
		sb.WriteString("\n\n已读取文件：\n- ")
		sb.WriteString(strings.Join(c.ReadFiles, "\n- "))
	}
	if len(c.ModifiedFiles) > 0 {
		sb.WriteString("\n\n已修改文件：\n- ")
		sb.WriteString(strings.Join(c.ModifiedFiles, "\n- "))
	}
	return sb.String()
}

func buildCompactionRecord(seq int, c compactionRecord, now time.Time) TranscriptRecord {
	payload, _ := json.Marshal(c)
	return TranscriptRecord{
		Seq:       seq,
		Kind:      TranscriptCompaction,
		Content:   c.Summary,
		Payload:   payload,
		CreatedAt: now,
	}
}

func (a *Adapter) compactTranscript(
	ctx context.Context,
	ref agents.SessionRef,
	state *sessionState,
	endpoint ModelEndpoint,
	keepTokens int,
	force bool,
	extraPrompt string,
) (*compactionRecord, bool, error) {
	records, err := a.loadTranscriptRecords(ctx, ref.SessionID)
	if err != nil {
		return nil, false, err
	}
	prior, toSummarize, keepFromSeq, ok := selectCompactionSplit(records, keepTokens, force)
	if !ok {
		return nil, false, nil
	}

	readFiles, modifiedFiles := extractTrackedFiles(prior, toSummarize)
	serialized := serializeRecordsForSummary(prior, toSummarize)
	if len(serialized) > 120*1024 {
		serialized = serialized[len(serialized)-120*1024:]
	}

	sysPrompt := compactionSystemPrompt
	if strings.TrimSpace(extraPrompt) != "" {
		sysPrompt += "\n\n额外压缩要求：\n" + strings.TrimSpace(extraPrompt)
	}
	req := []chatMessage{
		textMessage("system", sysPrompt),
		textMessage("user", "请压缩以下历史对话：\n\n"+serialized),
	}
	res, err := a.completions.streamChat(ctx, endpoint, req, nil, nil)
	if err != nil {
		return nil, false, err
	}
	summary := strings.TrimSpace(res.Text)
	if summary == "" {
		return nil, false, nil
	}

	rec := compactionRecord{
		Summary:       summary,
		KeepFromSeq:   keepFromSeq,
		ReadFiles:     readFiles,
		ModifiedFiles: modifiedFiles,
	}
	a.recordSession(ref, state, func(seq int) ([]TranscriptRecord, error) {
		return []TranscriptRecord{buildCompactionRecord(seq, rec, a.now())}, nil
	})
	return &rec, true, nil
}
