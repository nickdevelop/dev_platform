package projects

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// GitStatusItem represents one changed file in a git workspace.
type GitStatusItem struct {
	Path   string `json:"path"`
	Status string `json:"status"` // "modified", "added", "deleted", "untracked", "renamed"
	Staged bool   `json:"staged"`
}

// GitStatus inspects the working directory with `git status --porcelain`.
// If the directory is not inside a git work tree or git is unavailable,
// it returns an empty slice without an error.
func (s *Service) GitStatus(ctx context.Context, projectID uint, worktreeID ...uint) ([]GitStatusItem, error) {
	return s.GitStatusWithRef(ctx, projectID, "", worktreeID...)
}

// GitStatusWithRef inspects changed files in the working directory (when commitRef is empty)
// or within a specific commit (when commitRef is provided).
func (s *Service) GitStatusWithRef(ctx context.Context, projectID uint, commitRef string, worktreeID ...uint) ([]GitStatusItem, error) {
	rootDir, err := s.workspaceRoot(projectID, worktreeID...)
	if err != nil {
		return nil, err
	}
	if !s.isGitDir(ctx, rootDir) {
		return []GitStatusItem{}, nil
	}

	cleanRef := strings.TrimSpace(commitRef)
	if cleanRef != "" {
		if !isValidCommitRef(cleanRef) {
			return nil, ErrInvalidTarget
		}
		return s.gitCommitStatus(ctx, rootDir, cleanRef)
	}

	return s.gitWorkingStatus(ctx, rootDir)
}

func (s *Service) gitWorkingStatus(ctx context.Context, rootDir string) ([]GitStatusItem, error) {
	// porcelain output format: XY <path> or XY <orig> -> <path>
	out, err := gitOutputLimit(ctx, rootDir, 2<<20, "status", "--porcelain")
	if err != nil {
		return []GitStatusItem{}, nil
	}

	var items []GitStatusItem
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) < 4 {
			continue
		}
		x := line[0]
		y := line[1]
		rawPath := strings.TrimSpace(line[3:])
		if strings.Contains(rawPath, " -> ") {
			parts := strings.Split(rawPath, " -> ")
			rawPath = parts[len(parts)-1]
		}
		cleanPath := filepath.ToSlash(strings.Trim(rawPath, "\""))

		// Check index (staged)
		if x != ' ' && x != '?' && x != '!' {
			status := "modified"
			switch x {
			case 'A':
				status = "added"
			case 'D':
				status = "deleted"
			case 'R':
				status = "renamed"
			case 'C':
				status = "copied"
			case 'M':
				status = "modified"
			}
			items = append(items, GitStatusItem{
				Path:   cleanPath,
				Status: status,
				Staged: true,
			})
		}

		// Check worktree (unstaged)
		if y != ' ' && y != '!' {
			status := "modified"
			if x == '?' && y == '?' {
				status = "untracked"
			} else {
				switch y {
				case 'M':
					status = "modified"
				case 'D':
					status = "deleted"
				case 'A':
					status = "added"
				}
			}
			items = append(items, GitStatusItem{
				Path:   cleanPath,
				Status: status,
				Staged: false,
			})
		}
	}

	return items, nil
}

func (s *Service) gitCommitStatus(ctx context.Context, rootDir, commitRef string) ([]GitStatusItem, error) {
	// diff-tree output: <status-letter><score?>\t<path> or <status-letter><score?>\t<orig>\t<path>
	out, err := gitOutputLimit(ctx, rootDir, 2<<20, "diff-tree", "--no-commit-id", "--name-status", "--root", "-r", commitRef)
	if err != nil {
		return []GitStatusItem{}, nil
	}

	var items []GitStatusItem
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		code := strings.TrimSpace(parts[0])
		rawPath := strings.TrimSpace(parts[len(parts)-1])
		cleanPath := filepath.ToSlash(strings.Trim(rawPath, "\""))

		status := "modified"
		if len(code) > 0 {
			switch code[0] {
			case 'A':
				status = "added"
			case 'D':
				status = "deleted"
			case 'R':
				status = "renamed"
			case 'M':
				status = "modified"
			}
		}

		items = append(items, GitStatusItem{
			Path:   cleanPath,
			Status: status,
		})
	}

	return items, nil
}

// WorkspaceFileChange describes one changed file in a project/worktree with line statistics
// and a lightweight state signature for turn-over-turn baseline comparison.
type WorkspaceFileChange struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	Staged    bool   `json:"staged,omitempty"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Signature string `json:"signature,omitempty"`
}

// WorkspaceChangeSummary summarizes current working tree changes for a project or worktree.
type WorkspaceChangeSummary struct {
	IsGit bool                  `json:"isGit"`
	Files []WorkspaceFileChange `json:"files"`
}

// WorkspaceChangeStats returns deduplicated working-tree changes along with line counts
// and file signatures for turn-level delta detection.
func (s *Service) WorkspaceChangeStats(ctx context.Context, projectID uint, worktreeID ...uint) (WorkspaceChangeSummary, error) {
	rootDir, err := s.workspaceRoot(projectID, worktreeID...)
	if err != nil {
		return WorkspaceChangeSummary{}, err
	}
	if !s.isGitDir(ctx, rootDir) {
		return WorkspaceChangeSummary{IsGit: false, Files: []WorkspaceFileChange{}}, nil
	}

	items, err := s.gitWorkingStatus(ctx, rootDir)
	if err != nil {
		return WorkspaceChangeSummary{IsGit: true, Files: []WorkspaceFileChange{}}, nil
	}

	numstats := readGitNumstat(ctx, rootDir)
	byPath := make(map[string]int, len(items))
	files := make([]WorkspaceFileChange, 0, len(items))

	for _, item := range items {
		if idx, exists := byPath[item.Path]; exists {
			if !item.Staged {
				files[idx].Status = item.Status
			}
			files[idx].Staged = files[idx].Staged || item.Staged
			continue
		}
		stat := numstats[item.Path]
		additions, deletions := stat[0], stat[1]
		if item.Status == "untracked" && additions == 0 && deletions == 0 {
			additions = countUntrackedLines(filepath.Join(rootDir, filepath.FromSlash(item.Path)))
		}
		sig := buildFileChangeSignature(rootDir, item.Path, item.Status, item.Staged, additions, deletions)
		byPath[item.Path] = len(files)
		files = append(files, WorkspaceFileChange{
			Path:      item.Path,
			Status:    item.Status,
			Staged:    item.Staged,
			Additions: additions,
			Deletions: deletions,
			Signature: sig,
		})
	}

	return WorkspaceChangeSummary{
		IsGit: true,
		Files: files,
	}, nil
}

func readGitNumstat(ctx context.Context, rootDir string) map[string][2]int {
	stats := make(map[string][2]int)
	out, err := gitOutputLimit(ctx, rootDir, 2<<20, "diff", "--numstat", "HEAD")
	if err != nil {
		// Fallback for repos without HEAD commit yet.
		out1, _ := gitOutputLimit(ctx, rootDir, 1<<20, "diff", "--numstat")
		out2, _ := gitOutputLimit(ctx, rootDir, 1<<20, "diff", "--cached", "--numstat")
		parseNumstatInto(out1, stats)
		parseNumstatInto(out2, stats)
		return stats
	}
	parseNumstatInto(out, stats)
	return stats
}

func parseNumstatInto(out string, stats map[string][2]int) {
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		add, _ := strconv.Atoi(strings.TrimSpace(parts[0]))
		del, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
		rawPath := strings.TrimSpace(parts[len(parts)-1])
		cleanPath := filepath.ToSlash(strings.Trim(rawPath, "\""))
		if cleanPath == "" {
			continue
		}
		cur := stats[cleanPath]
		stats[cleanPath] = [2]int{cur[0] + add, cur[1] + del}
	}
}

func countUntrackedLines(fullPath string) int {
	const maxInspectBytes = 256 * 1024
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > maxInspectBytes {
		return 0
	}
	data, err := os.ReadFile(fullPath)
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		return 0
	}
	lines := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		lines++
	}
	return lines
}

func buildFileChangeSignature(rootDir, relPath, status string, staged bool, additions, deletions int) string {
	fullPath := filepath.Join(rootDir, filepath.FromSlash(relPath))
	if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
		return fmt.Sprintf("%s|%t|%d|%d|%d|%d", status, staged, additions, deletions, info.Size(), info.ModTime().UnixNano())
	}
	return fmt.Sprintf("%s|%t|%d|%d|missing", status, staged, additions, deletions)
}
