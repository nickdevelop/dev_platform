package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

type readFileArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset,omitempty"` // 1-based start line
	Limit  int    `json:"limit,omitempty"`  // max lines, default 2000
}

func handleRead(ctx context.Context, workDir string, argsJSON string) (string, error) {
	var args readFileArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("invalid read arguments: %w", err)
	}
	if strings.TrimSpace(args.Path) == "" {
		return "", errors.New("read: path is required")
	}

	targetPath, err := ResolveReadPath(workDir, args.Path)
	if err != nil {
		return "", err
	}

	info, err := os.Stat(targetPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("file not found: %s", args.Path)
		}
		return "", fmt.Errorf("stat file: %w", err)
	}

	if info.IsDir() {
		return "", fmt.Errorf("%s is a directory, use ls instead", args.Path)
	}

	file, err := os.Open(targetPath)
	if err != nil {
		return "", fmt.Errorf("open file: %w", err)
	}
	defer file.Close()

	// Check if binary
	buffer := make([]byte, 512)
	n, _ := file.Read(buffer)
	_, _ = file.Seek(0, io.SeekStart)

	mime := http.DetectContentType(buffer[:n])
	if isBinaryMime(mime, buffer[:n]) {
		return fmt.Sprintf("[Binary file: %s, size: %d bytes, mime: %s]", args.Path, info.Size(), mime), nil
	}

	offset := args.Offset
	if offset <= 0 {
		offset = 1
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 2000
	} else if limit > 5000 {
		limit = 5000
	}

	var sb strings.Builder
	scanner := bufio.NewScanner(file)
	// Support long lines (up to 1MB)
	buf := make([]byte, 64*1024)
	scanner.Buffer(buf, 1024*1024)

	lineNum := 0
	linesRead := 0
	hasMore := false

	for scanner.Scan() {
		lineNum++
		if lineNum < offset {
			continue
		}
		if linesRead >= limit {
			hasMore = true
			break
		}
		linesRead++
		sb.WriteString(fmt.Sprintf("%d: %s\n", lineNum, scanner.Text()))
	}

	if err := scanner.Err(); err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read file lines: %w", err)
	}

	if linesRead == 0 && lineNum < offset {
		return fmt.Sprintf("[File %s has only %d lines; requested offset was %d]", args.Path, lineNum, offset), nil
	}

	// Record file snapshot in session context when active so edit can verify
	// read-before-edit and detect external modifications.
	if sc := SessionContextFrom(ctx); sc != nil {
		if fullBytes, rerr := os.ReadFile(targetPath); rerr == nil {
			sc.RecordFileState(targetPath, info, fullBytes)
		}
	}

	rawOut := sb.String()
	trunc := TruncateHead(rawOut, limit, DefaultMaxOutputBytes)
	if trunc.FirstLineExceedsLimit {
		return fmt.Sprintf("[Line %d in %s exceeds %s byte limit; file cannot be displayed inline]",
			offset, args.Path, FormatSize(DefaultMaxOutputBytes)), nil
	}
	if trunc.Truncated {
		nextOffset := offset + trunc.OutputLines
		return trunc.Content + fmt.Sprintf("\n[... output truncated at %s (%d lines shown starting at line %d). Use offset=%d to read more ...]\n",
			FormatSize(trunc.OutputBytes), trunc.OutputLines, offset, nextOffset), nil
	}
	if hasMore {
		sb.WriteString(fmt.Sprintf("\n[... output truncated: read %d lines starting at line %d. Use offset=%d to read more ...]\n", limit, offset, lineNum))
	}

	return sb.String(), nil
}

type writeFileArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func handleWrite(ctx context.Context, workDir string, argsJSON string) (string, error) {
	var args writeFileArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("invalid write arguments: %w", err)
	}
	if strings.TrimSpace(args.Path) == "" {
		return "", errors.New("write: path is required")
	}

	targetPath, err := SafeResolveWritePath(workDir, args.Path)
	if err != nil {
		return "", err
	}

	if sc := SessionContextFrom(ctx); sc != nil {
		if info, serr := os.Stat(targetPath); serr == nil && !info.IsDir() {
			if existing, rerr := os.ReadFile(targetPath); rerr == nil {
				if cerr := sc.CheckEditable(targetPath, args.Path, info, existing); cerr != nil {
					return "", cerr
				}
			}
		}
	}

	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create parent directory: %w", err)
	}

	newBytes := []byte(args.Content)
	if err := os.WriteFile(targetPath, newBytes, 0o644); err != nil {
		return "", fmt.Errorf("write file: %w", err)
	}
	if sc := SessionContextFrom(ctx); sc != nil {
		info, _ := os.Stat(targetPath)
		sc.RecordFileState(targetPath, info, newBytes)
	}

	lineCount := strings.Count(args.Content, "\n")
	if len(args.Content) > 0 && !strings.HasSuffix(args.Content, "\n") {
		lineCount++
	}

	return fmt.Sprintf("Successfully wrote %d bytes (%d lines) to %s", len(args.Content), lineCount, args.Path), nil
}

type editFileArgs struct {
	Path       string `json:"path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all,omitempty"`
}

func handleEdit(ctx context.Context, workDir string, argsJSON string) (string, error) {
	var args editFileArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("invalid edit arguments: %w", err)
	}
	if strings.TrimSpace(args.Path) == "" {
		return "", errors.New("edit: path is required")
	}
	if args.OldString == "" {
		return "", errors.New("edit: old_string is required")
	}
	if args.OldString == args.NewString {
		return "", errors.New("edit: old_string and new_string must differ")
	}

	targetPath, err := SafeResolveWritePath(workDir, args.Path)
	if err != nil {
		return "", err
	}

	info, err := os.Stat(targetPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("file not found: %s", args.Path)
		}
		return "", fmt.Errorf("stat file: %w", err)
	}

	contentBytes, err := os.ReadFile(targetPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("file not found: %s", args.Path)
		}
		return "", fmt.Errorf("read file for edit: %w", err)
	}
	if sc := SessionContextFrom(ctx); sc != nil {
		if cerr := sc.CheckEditable(targetPath, args.Path, info, contentBytes); cerr != nil {
			return "", cerr
		}
	}
	content := string(contentBytes)

	newContent, replacementsMade, err := applyEditMatch(content, args.OldString, args.NewString, args.ReplaceAll, args.Path)
	if err != nil {
		return "", err
	}

	newBytes := []byte(newContent)
	if err := os.WriteFile(targetPath, newBytes, 0o644); err != nil {
		return "", fmt.Errorf("save edited file: %w", err)
	}
	if sc := SessionContextFrom(ctx); sc != nil {
		newInfo, _ := os.Stat(targetPath)
		sc.RecordFileState(targetPath, newInfo, newBytes)
	}

	return fmt.Sprintf("Successfully replaced %d occurrence(s) in %s", replacementsMade, args.Path), nil
}

type lsArgs struct {
	Path  string `json:"path,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

type dirEntryItem struct {
	Name  string `json:"name"`
	IsDir bool   `json:"is_dir"`
	Size  int64  `json:"size,omitempty"`
}

const (
	defaultLSLimit = 500
	maxLSLimit     = 2000
)

func handleLS(ctx context.Context, workDir string, argsJSON string) (string, error) {
	var args lsArgs
	if strings.TrimSpace(argsJSON) != "" {
		_ = json.Unmarshal([]byte(argsJSON), &args)
	}
	if args.Path == "" {
		args.Path = "."
	}
	limit := args.Limit
	if limit <= 0 {
		limit = defaultLSLimit
	} else if limit > maxLSLimit {
		limit = maxLSLimit
	}

	targetPath, err := ResolveReadPath(workDir, args.Path)
	if err != nil {
		return "", err
	}

	info, err := os.Stat(targetPath)
	if err != nil {
		return "", fmt.Errorf("ls: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("ls: %s is not a directory", args.Path)
	}

	entries, err := os.ReadDir(targetPath)
	if err != nil {
		return "", fmt.Errorf("list directory: %w", err)
	}

	var dirs []dirEntryItem
	var files []dirEntryItem

	for _, entry := range entries {
		name := entry.Name()
		// Always ignore .git directory
		if name == ".git" {
			continue
		}

		entryInfo, err := entry.Info()
		if err != nil {
			continue
		}

		if entry.IsDir() {
			dirs = append(dirs, dirEntryItem{
				Name:  name + "/",
				IsDir: true,
			})
		} else {
			files = append(files, dirEntryItem{
				Name:  name,
				IsDir: false,
				Size:  entryInfo.Size(),
			})
		}
	}

	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Name < dirs[j].Name })
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })

	totalEntries := len(dirs) + len(files)
	if totalEntries == 0 {
		return fmt.Sprintf("Directory %s is empty.", args.Path), nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Directory %s (%d entries):\n", args.Path, totalEntries))
	shown := 0
	for _, d := range dirs {
		if shown >= limit {
			break
		}
		sb.WriteString(fmt.Sprintf("  [DIR]  %s\n", d.Name))
		shown++
	}
	for _, f := range files {
		if shown >= limit {
			break
		}
		sb.WriteString(fmt.Sprintf("  [FILE] %-30s (%d bytes)\n", f.Name, f.Size))
		shown++
	}

	raw := sb.String()
	trunc := TruncateHead(raw, DefaultMaxOutputLines, DefaultMaxOutputBytes)
	out := trunc.Content
	if trunc.Truncated {
		out += fmt.Sprintf("\n[... output truncated at %s; showing %d of %d entries ...]\n",
			FormatSize(trunc.OutputBytes), shown, totalEntries)
	} else if totalEntries > shown {
		out += fmt.Sprintf("\n[... %d entries limit reached (%d total entries). Increase limit or narrow path ...]\n",
			limit, totalEntries)
	}
	return out, nil
}

func isBinaryMime(mime string, sample []byte) bool {
	if strings.HasPrefix(mime, "text/") {
		return false
	}
	if strings.Contains(mime, "json") || strings.Contains(mime, "xml") || strings.Contains(mime, "javascript") {
		return false
	}
	// Check for null bytes in sample
	if bytes.IndexByte(sample, 0) != -1 {
		return true
	}
	return !utf8.Valid(sample)
}
