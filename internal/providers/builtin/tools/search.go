package tools

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"devplatform/internal/core/platform"
)

type toolBinManagerKey struct{}

func withToolBinManager(ctx context.Context, mgr *toolBinManager) context.Context {
	if mgr == nil {
		return ctx
	}
	return context.WithValue(ctx, toolBinManagerKey{}, mgr)
}

func toolBinManagerFrom(ctx context.Context) *toolBinManager {
	if ctx == nil {
		return nil
	}
	mgr, _ := ctx.Value(toolBinManagerKey{}).(*toolBinManager)
	return mgr
}

const (
	defaultFindLimit = 1000
	maxFindLimit     = 2000
	defaultGrepLimit = 100
	maxGrepLimit     = 500
)

type findArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

func handleFind(ctx context.Context, workDir string, argsJSON string) (string, error) {
	var args findArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("invalid find arguments: %w", err)
	}
	if strings.TrimSpace(args.Pattern) == "" {
		return "", errors.New("find: pattern is required")
	}

	searchRoot := "."
	if strings.TrimSpace(args.Path) != "" {
		searchRoot = args.Path
	}

	targetRoot, err := SafeResolvePath(workDir, searchRoot)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(targetRoot)
	if err != nil {
		return "", fmt.Errorf("find: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("find: %s is not a directory", searchRoot)
	}

	limit := args.Limit
	if limit <= 0 {
		limit = defaultFindLimit
	} else if limit > maxFindLimit {
		limit = maxFindLimit
	}

	cleanWorkDir, _ := filepath.Abs(filepath.Clean(workDir))

	var matches []string
	var truncatedByLimit bool
	usedNative := false

	if mgr := toolBinManagerFrom(ctx); mgr != nil {
		if fdPath := mgr.Resolve("fd"); fdPath != "" {
			if nativeMatches, nativeTrunc, ok := runFdSearch(ctx, fdPath, cleanWorkDir, targetRoot, args.Pattern, limit); ok {
				matches = nativeMatches
				truncatedByLimit = nativeTrunc
				usedNative = true
			}
		}
	}

	if !usedNative {
		var goErr error
		matches, truncatedByLimit, goErr = runGoFindSearch(ctx, cleanWorkDir, targetRoot, args.Pattern, limit)
		if goErr != nil {
			return "", goErr
		}
	}

	if len(matches) == 0 {
		return fmt.Sprintf("No files found matching %q in %s", args.Pattern, searchRoot), nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Found %d matching file(s) for %q:\n", len(matches), args.Pattern))
	for _, m := range matches {
		sb.WriteString(fmt.Sprintf("  %s\n", m))
	}
	if truncatedByLimit {
		sb.WriteString(fmt.Sprintf("\n[... truncated at %d matches. Refine your pattern or increase limit ...]\n", limit))
	}

	raw := sb.String()
	trunc := TruncateHead(raw, DefaultMaxOutputLines, DefaultMaxOutputBytes)
	if !trunc.Truncated {
		return raw, nil
	}
	return formatHeadTruncatedOutput(ctx, "find", raw, trunc), nil
}

func runFdSearch(ctx context.Context, fdPath, cleanWorkDir, targetRoot, pattern string, limit int) ([]string, bool, bool) {
	fdArgs := []string{"--color=never", "--hidden", "--exclude", ".git"}
	if !isInsideGitRepo(targetRoot) {
		fdArgs = append(fdArgs, "--no-require-git")
	}
	cleanPattern := strings.TrimPrefix(pattern, "./")
	fdArgs = append(fdArgs, "--glob", cleanPattern, "--max-results", strconv.Itoa(limit+1), ".", ".")

	cmd := exec.CommandContext(ctx, fdPath, fdArgs...)
	cmd.Dir = targetRoot
	cmd.Stdin = nil
	configureSubprocess(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, false
	}
	if err := cmd.Start(); err != nil {
		return nil, false, false
	}
	_ = platform.New().Process().Attach(cmd.Process)

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 32*1024), 1024*1024)
	var matches []string
	truncatedByLimit := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		line = strings.TrimPrefix(line, "./")
		absMatch := filepath.Join(targetRoot, filepath.FromSlash(line))
		rel, rerr := filepath.Rel(cleanWorkDir, absMatch)
		if rerr != nil {
			continue
		}
		slashRel := filepath.ToSlash(rel)
		if strings.HasSuffix(line, "/") && !strings.HasSuffix(slashRel, "/") {
			slashRel += "/"
		}
		matches = append(matches, slashRel)
		if len(matches) > limit {
			truncatedByLimit = true
			matches = matches[:limit]
			break
		}
	}

	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, false, false
	}
	if waitErr != nil && len(matches) == 0 {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			return nil, false, false
		}
	}
	return matches, truncatedByLimit, true
}

func runGoFindSearch(ctx context.Context, cleanWorkDir, targetRoot, pattern string, limit int) ([]string, bool, error) {
	cleanPattern := strings.TrimPrefix(pattern, "./")
	re, err := regexp.Compile(globToRegex(cleanPattern))
	if err != nil {
		return nil, false, fmt.Errorf("invalid pattern %q: %w", pattern, err)
	}

	matchers := map[string]*gitignoreMatcher{
		targetRoot: (&gitignoreMatcher{}).cloneWithDir("", targetRoot),
	}

	var matches []string
	truncatedByLimit := false

	err = filepath.WalkDir(targetRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		name := d.Name()
		if d.IsDir() {
			if name == ".git" {
				return filepath.SkipDir
			}
			if p != targetRoot {
				parentMatcher := matchers[filepath.Dir(p)]
				relToRoot, _ := filepath.Rel(targetRoot, p)
				slashRootRel := filepath.ToSlash(relToRoot)
				if parentMatcher != nil && parentMatcher.isIgnored(slashRootRel, true) {
					return filepath.SkipDir
				}
				if parentMatcher != nil {
					matchers[p] = parentMatcher.cloneWithDir(slashRootRel, p)
				}
			}
			return nil
		}

		relToRoot, _ := filepath.Rel(targetRoot, p)
		slashRootRel := filepath.ToSlash(relToRoot)
		if parentMatcher := matchers[filepath.Dir(p)]; parentMatcher != nil && parentMatcher.isIgnored(slashRootRel, false) {
			return nil
		}

		relToWork, err := filepath.Rel(cleanWorkDir, p)
		if err != nil {
			return nil
		}
		slashWorkRel := filepath.ToSlash(relToWork)

		if re.MatchString(slashRootRel) || re.MatchString(slashWorkRel) || re.MatchString(name) {
			matches = append(matches, slashWorkRel)
			if len(matches) >= limit {
				truncatedByLimit = true
				return io.EOF
			}
		}
		return nil
	})

	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, fmt.Errorf("find: %w", err)
	}
	return matches, truncatedByLimit, nil
}

type grepArgs struct {
	Pattern    string `json:"pattern"`
	Path       string `json:"path,omitempty"`
	Glob       string `json:"glob,omitempty"`
	Include    string `json:"include,omitempty"` // backward-compatible alias for glob
	IgnoreCase bool   `json:"ignore_case,omitempty"`
	Literal    bool   `json:"literal,omitempty"`
	Context    int    `json:"context,omitempty"`
	Limit      int    `json:"limit,omitempty"`
}

func handleGrep(ctx context.Context, workDir string, argsJSON string) (string, error) {
	var args grepArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("invalid grep arguments: %w", err)
	}
	if strings.TrimSpace(args.Pattern) == "" {
		return "", errors.New("grep: pattern is required")
	}

	searchRoot := "."
	if strings.TrimSpace(args.Path) != "" {
		searchRoot = args.Path
	}

	targetRoot, err := SafeResolvePath(workDir, searchRoot)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(targetRoot)
	if err != nil {
		return "", fmt.Errorf("grep: %w", err)
	}
	isDir := info.IsDir()

	limit := args.Limit
	if limit <= 0 {
		limit = defaultGrepLimit
	} else if limit > maxGrepLimit {
		limit = maxGrepLimit
	}
	contextLines := args.Context
	if contextLines < 0 {
		contextLines = 0
	} else if contextLines > 20 {
		contextLines = 20
	}
	globFilter := strings.TrimSpace(args.Glob)
	if globFilter == "" {
		globFilter = strings.TrimSpace(args.Include)
	}

	cleanWorkDir, _ := filepath.Abs(filepath.Clean(workDir))

	var outputLines []string
	var matchCount int
	var truncatedByLimit bool
	usedNative := false

	if mgr := toolBinManagerFrom(ctx); mgr != nil {
		if rgPath := mgr.Resolve("rg"); rgPath != "" {
			lines, count, truncLimit, rgErr, ok := runRgSearch(
				ctx, rgPath, cleanWorkDir, targetRoot, isDir,
				args.Pattern, globFilter, args.IgnoreCase, args.Literal, contextLines, limit,
			)
			if rgErr != nil {
				return "", rgErr
			}
			if ok {
				outputLines = lines
				matchCount = count
				truncatedByLimit = truncLimit
				usedNative = true
			}
		}
	}

	if !usedNative {
		lines, count, truncLimit, goErr := runGoGrepSearch(
			ctx, cleanWorkDir, targetRoot, isDir,
			args.Pattern, globFilter, args.IgnoreCase, args.Literal, contextLines, limit,
		)
		if goErr != nil {
			return "", goErr
		}
		outputLines = lines
		matchCount = count
		truncatedByLimit = truncLimit
	}

	if matchCount == 0 {
		return fmt.Sprintf("No matches found for pattern %q in %s", args.Pattern, searchRoot), nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Found %d match(es) for %q:\n", matchCount, args.Pattern))
	for _, ml := range outputLines {
		sb.WriteString(ml + "\n")
	}
	if truncatedByLimit {
		sb.WriteString(fmt.Sprintf("\n[... truncated at %d matches ...]\n", limit))
	}

	raw := sb.String()
	trunc := TruncateHead(raw, DefaultMaxOutputLines, DefaultMaxOutputBytes)
	if !trunc.Truncated {
		return raw, nil
	}
	return formatHeadTruncatedOutput(ctx, "grep", raw, trunc), nil
}

type rgJSONEvent struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

type rgTextField struct {
	Text  string `json:"text"`
	Bytes string `json:"bytes"`
}

func (f rgTextField) decode() string {
	if f.Text != "" {
		return f.Text
	}
	if f.Bytes != "" {
		if raw, err := base64.StdEncoding.DecodeString(f.Bytes); err == nil {
			return string(raw)
		}
	}
	return ""
}

type rgLineData struct {
	Path       rgTextField `json:"path"`
	Lines      rgTextField `json:"lines"`
	LineNumber int         `json:"line_number"`
}

func runRgSearch(
	ctx context.Context,
	rgPath, cleanWorkDir, targetRoot string,
	isDir bool,
	pattern, globFilter string,
	ignoreCase, literal bool,
	contextLines, limit int,
) ([]string, int, bool, error, bool) {
	rgArgs := []string{"--no-config", "--json", "--line-number", "--color=never", "--hidden", "--glob", "!.git"}
	if ignoreCase {
		rgArgs = append(rgArgs, "--ignore-case")
	}
	if literal {
		rgArgs = append(rgArgs, "--fixed-strings")
	}
	if globFilter != "" {
		normalizedGlob := normalizeRgGlob(globFilter)
		rgArgs = append(rgArgs, "--glob", normalizedGlob)
	}
	if contextLines > 0 {
		rgArgs = append(rgArgs, "--context", strconv.Itoa(contextLines))
	}
	if isDir {
		rgArgs = append(rgArgs, "--", pattern, ".")
	} else {
		rgArgs = append(rgArgs, "--", pattern, targetRoot)
	}

	cmd := exec.CommandContext(ctx, rgPath, rgArgs...)
	if isDir {
		cmd.Dir = targetRoot
	} else {
		cmd.Dir = cleanWorkDir
	}
	cmd.Stdin = nil
	configureSubprocess(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, false, nil, false
	}
	var stderrBuf limitedBuffer
	stderrBuf.limit = 64 * 1024
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		return nil, 0, false, nil, false
	}
	_ = platform.New().Process().Attach(cmd.Process)

	formatRel := func(rawPath string) string {
		clean := strings.TrimPrefix(rawPath, "./")
		var absPath string
		if filepath.IsAbs(clean) {
			absPath = clean
		} else if isDir {
			absPath = filepath.Join(targetRoot, filepath.FromSlash(clean))
		} else {
			absPath = filepath.Join(cleanWorkDir, filepath.FromSlash(clean))
		}
		if rel, rerr := filepath.Rel(cleanWorkDir, absPath); rerr == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
		return filepath.ToSlash(clean)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	var outLines []string
	matchCount := 0
	limitHit := false
	truncatedByLimit := false
	trailingContextEnd := 0
	lastMatchFile := ""
	killedForLimit := false

	for scanner.Scan() {
		lineBytes := scanner.Bytes()
		if len(lineBytes) == 0 {
			continue
		}
		var ev rgJSONEvent
		if err := json.Unmarshal(lineBytes, &ev); err != nil {
			continue
		}
		if ev.Type != "match" && ev.Type != "context" {
			continue
		}
		var data rgLineData
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			continue
		}
		filePath := data.Path.decode()
		lineText := sanitizeSearchLine(data.Lines.decode())
		relPath := formatRel(filePath)

		if ev.Type == "match" {
			if limitHit {
				truncatedByLimit = true
				killedForLimit = true
				if cmd.Process != nil {
					_ = platform.New().Process().Terminate(cmd.Process.Pid)
				}
				break
			}
			matchCount++
			if contextLines > 0 && lastMatchFile != "" && lastMatchFile != relPath {
				outLines = append(outLines, "--")
			}
			lastMatchFile = relPath
			outLines = append(outLines, fmt.Sprintf("%s:%d: %s", relPath, data.LineNumber, lineText))
			if matchCount >= limit {
				limitHit = true
				trailingContextEnd = data.LineNumber + contextLines
				if contextLines == 0 {
					// Keep scanning briefly only to detect whether another match exists;
					// if not needed, stop at next match event.
					continue
				}
			}
			continue
		}

		// ev.Type == "context"
		if limitHit {
			if relPath != lastMatchFile || data.LineNumber > trailingContextEnd {
				continue
			}
		}
		outLines = append(outLines, fmt.Sprintf("%s-%d- %s", relPath, data.LineNumber, lineText))
	}

	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, 0, false, ctx.Err(), true
	}
	if !killedForLimit && waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			code := exitErr.ExitCode()
			if code == 1 {
				// ripgrep exit 1 = no matches
				return nil, 0, false, nil, true
			}
			errMsg := strings.TrimSpace(stderrBuf.String())
			if errMsg != "" {
				return nil, 0, false, fmt.Errorf("grep error: %s", errMsg), true
			}
		}
		return nil, 0, false, nil, false
	}

	return outLines, matchCount, truncatedByLimit, nil, true
}

func runGoGrepSearch(
	ctx context.Context,
	cleanWorkDir, targetRoot string,
	isDir bool,
	pattern, globFilter string,
	ignoreCase, literal bool,
	contextLines, limit int,
) ([]string, int, bool, error) {
	expr := pattern
	if literal {
		expr = regexp.QuoteMeta(pattern)
	}
	if ignoreCase {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		if !literal {
			fallback := regexp.QuoteMeta(pattern)
			if ignoreCase {
				fallback = "(?i)" + fallback
			}
			re = regexp.MustCompile(fallback)
		} else {
			return nil, 0, false, fmt.Errorf("grep: invalid pattern %q: %w", pattern, err)
		}
	}

	var globRe *regexp.Regexp
	if globFilter != "" {
		cleaned := strings.TrimPrefix(strings.TrimPrefix(globFilter, "!"), "./")
		if compiled, gerr := regexp.Compile(globToRegex(cleaned)); gerr == nil {
			globRe = compiled
		}
	}

	var outLines []string
	matchCount := 0
	truncatedByLimit := false

	scanFile := func(filePath string) error {
		relWork, _ := filepath.Rel(cleanWorkDir, filePath)
		slashRel := filepath.ToSlash(relWork)

		file, ferr := os.Open(filePath)
		if ferr != nil {
			return nil
		}
		defer file.Close()

		buf := make([]byte, 512)
		n, _ := file.Read(buf)
		if isBinaryMime("application/octet-stream", buf[:n]) {
			return nil
		}
		_, _ = file.Seek(0, 0)

		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

		var allLines []string
		if contextLines > 0 {
			for scanner.Scan() {
				allLines = append(allLines, scanner.Text())
			}
			if err := scanner.Err(); err != nil {
				return nil
			}
			lastEmitted := 0
			for idx, rawLine := range allLines {
				lineNum := idx + 1
				if !re.MatchString(rawLine) {
					continue
				}
				if matchCount >= limit {
					truncatedByLimit = true
					return io.EOF
				}
				matchCount++
				start := max(1, lineNum-contextLines)
				end := min(len(allLines), lineNum+contextLines)
				if lastEmitted > 0 && start > lastEmitted+1 {
					outLines = append(outLines, "--")
				}
				for ln := start; ln <= end; ln++ {
					if ln <= lastEmitted {
						continue
					}
					text := sanitizeSearchLine(allLines[ln-1])
					if ln == lineNum {
						outLines = append(outLines, fmt.Sprintf("%s:%d: %s", slashRel, ln, text))
					} else {
						outLines = append(outLines, fmt.Sprintf("%s-%d- %s", slashRel, ln, text))
					}
					lastEmitted = ln
				}
			}
			return nil
		}

		lineNum := 0
		for scanner.Scan() {
			lineNum++
			line := scanner.Text()
			if re.MatchString(line) {
				if matchCount >= limit {
					truncatedByLimit = true
					return io.EOF
				}
				matchCount++
				outLines = append(outLines, fmt.Sprintf("%s:%d: %s", slashRel, lineNum, sanitizeSearchLine(line)))
			}
		}
		return nil
	}

	if !isDir {
		err = scanFile(targetRoot)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, 0, false, fmt.Errorf("grep: %w", err)
		}
		return outLines, matchCount, truncatedByLimit, nil
	}

	matchers := map[string]*gitignoreMatcher{
		targetRoot: (&gitignoreMatcher{}).cloneWithDir("", targetRoot),
	}

	err = filepath.WalkDir(targetRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		name := d.Name()
		if d.IsDir() {
			if name == ".git" || name == "node_modules" || name == "vendor" {
				return filepath.SkipDir
			}
			if p != targetRoot {
				parentMatcher := matchers[filepath.Dir(p)]
				relToRoot, _ := filepath.Rel(targetRoot, p)
				slashRootRel := filepath.ToSlash(relToRoot)
				if parentMatcher != nil && parentMatcher.isIgnored(slashRootRel, true) {
					return filepath.SkipDir
				}
				if parentMatcher != nil {
					matchers[p] = parentMatcher.cloneWithDir(slashRootRel, p)
				}
			}
			return nil
		}

		relToRoot, _ := filepath.Rel(targetRoot, p)
		slashRootRel := filepath.ToSlash(relToRoot)
		if parentMatcher := matchers[filepath.Dir(p)]; parentMatcher != nil && parentMatcher.isIgnored(slashRootRel, false) {
			return nil
		}

		if globRe != nil {
			negated := strings.HasPrefix(globFilter, "!")
			matched := globRe.MatchString(name) || globRe.MatchString(slashRootRel)
			if negated {
				if matched {
					return nil
				}
			} else if !matched {
				return nil
			}
		}

		return scanFile(p)
	})

	if err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, false, fmt.Errorf("grep: %w", err)
	}
	return outLines, matchCount, truncatedByLimit, nil
}

func configureSubprocess(cmd *exec.Cmd) {
	osPlatform := platform.New()
	_ = osPlatform.Process().Configure(cmd)
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return osPlatform.Process().Terminate(cmd.Process.Pid)
	}
}

func isInsideGitRepo(dir string) bool {
	current := filepath.Clean(dir)
	for {
		if _, err := os.Stat(filepath.Join(current, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(current)
		if parent == current {
			return false
		}
		current = parent
	}
}

func normalizeRgGlob(g string) string {
	neg := ""
	if strings.HasPrefix(g, "!") {
		neg = "!"
		g = strings.TrimPrefix(g, "!")
	}
	g = strings.TrimPrefix(g, "./")
	return neg + g
}

func sanitizeSearchLine(line string) string {
	trimmed := strings.TrimRight(line, "\r\n")
	runes := []rune(trimmed)
	if len(runes) > MaxSearchLineChars {
		return string(runes[:MaxSearchLineChars]) + "..."
	}
	return trimmed
}

func formatHeadTruncatedOutput(ctx context.Context, prefix, full string, trunc TruncationResult) string {
	note := fmt.Sprintf("\n[... output truncated: showing first %d of %d lines (%s of %s)",
		trunc.OutputLines, trunc.TotalLines, FormatSize(trunc.OutputBytes), FormatSize(trunc.TotalBytes))
	if sc := SessionContextFrom(ctx); sc != nil {
		if path, err := sc.WriteTempOutput(prefix, full); err == nil {
			note += fmt.Sprintf(". Full output saved to %s; use read to inspect", path)
		}
	}
	note += " ...]\n"
	return trunc.Content + note
}

// globToRegex translates a glob pattern (*, **, ?) to an anchored regexp string.
// Specifically, "**/" matches zero or more directory segments.
func globToRegex(glob string) string {
	var sb strings.Builder
	sb.WriteString("^")

	chars := []rune(glob)
	for i := 0; i < len(chars); i++ {
		ch := chars[i]
		if ch == '*' {
			if i+1 < len(chars) && chars[i+1] == '*' {
				// We have "**"
				if i+2 < len(chars) && chars[i+2] == '/' {
					// "**/" matches zero or more directories, e.g. "foo/bar/" or ""
					sb.WriteString("(.*/)?")
					i += 2
					continue
				}
				sb.WriteString(".*")
				i++
			} else {
				sb.WriteString("[^/]*")
			}
		} else if ch == '?' {
			sb.WriteString("[^/]")
		} else if strings.ContainsRune(".+()|[]{}^$\\-", ch) {
			sb.WriteRune('\\')
			sb.WriteRune(ch)
		} else {
			sb.WriteRune(ch)
		}
	}
	sb.WriteString("$")
	return sb.String()
}
