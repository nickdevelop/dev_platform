package tools

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// DefaultMaxOutputLines caps tool output by line count (aligned with pi).
	DefaultMaxOutputLines = 2000
	// DefaultMaxOutputBytes caps tool output by UTF-8 byte length (aligned with pi).
	DefaultMaxOutputBytes = 50 * 1024
	// MaxSearchLineChars caps individual grep match line length before truncation.
	MaxSearchLineChars = 500
)

// TruncationResult describes the outcome of a head or tail truncation pass.
type TruncationResult struct {
	Content               string
	Truncated             bool
	TruncatedBy           string // "lines", "bytes", or ""
	TotalLines            int
	TotalBytes            int
	OutputLines           int
	OutputBytes           int
	LastLinePartial       bool
	FirstLineExceedsLimit bool
}

func splitLinesForTruncation(content string) []string {
	if content == "" {
		return nil
	}
	lines := strings.Split(content, "\n")
	if strings.HasSuffix(content, "\n") && len(lines) > 0 {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// TruncateHead keeps at most maxLines and maxBytes from the start of content,
// never splitting in the middle of a line.
func TruncateHead(content string, maxLines, maxBytes int) TruncationResult {
	if maxLines <= 0 {
		maxLines = DefaultMaxOutputLines
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxOutputBytes
	}

	totalBytes := len(content)
	lines := splitLinesForTruncation(content)
	totalLines := len(lines)

	if totalLines <= maxLines && totalBytes <= maxBytes {
		return TruncationResult{
			Content:     content,
			TotalLines:  totalLines,
			TotalBytes:  totalBytes,
			OutputLines: totalLines,
			OutputBytes: totalBytes,
		}
	}

	if totalLines > 0 && len(lines[0]) > maxBytes {
		return TruncationResult{
			Content:               "",
			Truncated:             true,
			TruncatedBy:           "bytes",
			TotalLines:            totalLines,
			TotalBytes:            totalBytes,
			FirstLineExceedsLimit: true,
		}
	}

	kept := make([]string, 0, min(totalLines, maxLines))
	bytesUsed := 0
	truncatedBy := "lines"

	for i := 0; i < len(lines) && i < maxLines; i++ {
		line := lines[i]
		lineBytes := len(line)
		if i > 0 {
			lineBytes++ // newline
		}
		if bytesUsed+lineBytes > maxBytes {
			truncatedBy = "bytes"
			break
		}
		kept = append(kept, line)
		bytesUsed += lineBytes
	}

	out := strings.Join(kept, "\n")
	return TruncationResult{
		Content:     out,
		Truncated:   true,
		TruncatedBy: truncatedBy,
		TotalLines:  totalLines,
		TotalBytes:  totalBytes,
		OutputLines: len(kept),
		OutputBytes: len(out),
	}
}

// TruncateTail keeps at most maxLines and maxBytes from the end of content,
// suitable for command output where errors and summaries appear at the end.
func TruncateTail(content string, maxLines, maxBytes int) TruncationResult {
	if maxLines <= 0 {
		maxLines = DefaultMaxOutputLines
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxOutputBytes
	}

	totalBytes := len(content)
	lines := splitLinesForTruncation(content)
	totalLines := len(lines)

	if totalLines <= maxLines && totalBytes <= maxBytes {
		return TruncationResult{
			Content:     content,
			TotalLines:  totalLines,
			TotalBytes:  totalBytes,
			OutputLines: totalLines,
			OutputBytes: totalBytes,
		}
	}

	keptRev := make([]string, 0, min(totalLines, maxLines))
	bytesUsed := 0
	truncatedBy := "lines"
	lastLinePartial := false

	for i := len(lines) - 1; i >= 0 && len(keptRev) < maxLines; i-- {
		line := lines[i]
		sep := 0
		if len(keptRev) > 0 {
			sep = 1
		}
		lineBytes := len(line) + sep
		if bytesUsed+lineBytes > maxBytes {
			truncatedBy = "bytes"
			remaining := maxBytes - bytesUsed - sep
			if len(keptRev) == 0 && remaining > 0 {
				partial := sliceLastUTF8Bytes(line, remaining)
				keptRev = append(keptRev, partial)
				lastLinePartial = true
			}
			break
		}
		keptRev = append(keptRev, line)
		bytesUsed += lineBytes
	}

	// Reverse keptRev into chronological order.
	for l, r := 0, len(keptRev)-1; l < r; l, r = l+1, r-1 {
		keptRev[l], keptRev[r] = keptRev[r], keptRev[l]
	}

	out := strings.Join(keptRev, "\n")
	return TruncationResult{
		Content:         out,
		Truncated:       true,
		TruncatedBy:     truncatedBy,
		TotalLines:      totalLines,
		TotalBytes:      totalBytes,
		OutputLines:     len(keptRev),
		OutputBytes:     len(out),
		LastLinePartial: lastLinePartial,
	}
}

func sliceLastUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) == 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// FormatSize formats byte counts cleanly for LLM truncation hints.
func FormatSize(bytes int) string {
	switch {
	case bytes < 1024:
		return fmt.Sprintf("%dB", bytes)
	case bytes < 1024*1024:
		return fmt.Sprintf("%.1fKB", float64(bytes)/1024)
	default:
		return fmt.Sprintf("%.1fMB", float64(bytes)/(1024*1024))
	}
}
