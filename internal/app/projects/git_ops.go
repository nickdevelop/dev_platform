package projects

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// validateBranchName enforces only the CLI-safety invariant git cannot guard
// on the command line: a non-empty name that does not start with `-` (which
// `git checkout` / `git worktree add -b` would parse as command options).
// Everything else — including any UTF-8 name and git's own ref rules — is
// left to git itself, whose error message is passed through on rejection.
func validateBranchName(branch string) bool {
	clean := strings.TrimSpace(branch)
	return clean != "" && !strings.HasPrefix(clean, "-")
}

// validateProjectRelPath validates that relPath is within the project root.
func (s *Service) validateProjectRelPath(projectRoot, relPath string) (string, error) {
	cleanRel := filepath.ToSlash(filepath.Clean(strings.TrimSpace(relPath)))
	if cleanRel == "" || cleanRel == "." {
		return "", ErrInvalidTarget
	}
	if strings.HasPrefix(cleanRel, "../") || cleanRel == ".." {
		return "", ErrPathEscaped
	}
	full := filepath.Join(projectRoot, filepath.FromSlash(cleanRel))
	rel, err := filepath.Rel(projectRoot, full)
	if err != nil || strings.HasPrefix(rel, "..") || rel == ".." {
		return "", ErrPathEscaped
	}
	return cleanRel, nil
}

// gitRun executes a git command in the directory, capturing stdout and stderr.
func gitRun(ctx context.Context, directory string, args ...string) (string, error) {
	full := append([]string{"-C", directory}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errText := strings.TrimSpace(stderr.String())
		if errText == "" {
			errText = strings.TrimSpace(stdout.String())
		}
		if errText == "" {
			errText = err.Error()
		}
		return "", fmt.Errorf("%w: %s", ErrGitOperationFailed, errText)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// StageFiles stages files in the git workspace. If paths is empty, it stages all changes (git add -A).
func (s *Service) StageFiles(ctx context.Context, projectID uint, paths []string, worktreeID ...uint) error {
	rootDir, err := s.workspaceRoot(projectID, worktreeID...)
	if err != nil {
		return err
	}
	if !s.isGitDir(ctx, rootDir) {
		return ErrNotGitRepo
	}

	if len(paths) == 0 {
		_, err := gitRun(ctx, rootDir, "add", "-A")
		return err
	}

	args := []string{"add", "-A", "--"}
	for _, p := range paths {
		valid, err := s.validateProjectRelPath(rootDir, p)
		if err != nil {
			return err
		}
		args = append(args, valid)
	}

	_, err = gitRun(ctx, rootDir, args...)
	return err
}

// UnstageFiles removes files from the git staging area. If paths is empty, it unstages all files.
func (s *Service) UnstageFiles(ctx context.Context, projectID uint, paths []string, worktreeID ...uint) error {
	rootDir, err := s.workspaceRoot(projectID, worktreeID...)
	if err != nil {
		return err
	}
	if !s.isGitDir(ctx, rootDir) {
		return ErrNotGitRepo
	}

	// Check if repository has commits
	_, hasCommitsErr := gitOutput(ctx, rootDir, "rev-parse", "--verify", "HEAD")
	if hasCommitsErr != nil {
		// New repository with no commits yet: use git rm --cached
		if len(paths) == 0 {
			_, err := gitRun(ctx, rootDir, "rm", "-r", "--cached", "--ignore-unmatch", ".")
			return err
		}
		args := []string{"rm", "-r", "--cached", "--ignore-unmatch", "--"}
		for _, p := range paths {
			valid, err := s.validateProjectRelPath(rootDir, p)
			if err != nil {
				return err
			}
			args = append(args, valid)
		}
		_, err := gitRun(ctx, rootDir, args...)
		return err
	}

	if len(paths) == 0 {
		_, err := gitRun(ctx, rootDir, "reset", "HEAD", "--", ".")
		return err
	}

	args := []string{"reset", "HEAD", "--"}
	for _, p := range paths {
		valid, err := s.validateProjectRelPath(rootDir, p)
		if err != nil {
			return err
		}
		args = append(args, valid)
	}

	_, err = gitRun(ctx, rootDir, args...)
	return err
}

// DiscardFileChanges discards working directory changes for a specific file.
// If the file is untracked, it deletes the file from the filesystem.
// If the file is tracked, it restores it using git checkout HEAD -- <path>.
func (s *Service) DiscardFileChanges(ctx context.Context, projectID uint, relPath string, worktreeID ...uint) error {
	rootDir, err := s.workspaceRoot(projectID, worktreeID...)
	if err != nil {
		return err
	}
	if !s.isGitDir(ctx, rootDir) {
		return ErrNotGitRepo
	}

	valid, err := s.validateProjectRelPath(rootDir, relPath)
	if err != nil {
		return err
	}

	fullPath := filepath.Join(rootDir, filepath.FromSlash(valid))

	// Check status of this file to determine if untracked
	items, err := s.GitStatus(ctx, projectID, worktreeID...)
	if err != nil {
		return err
	}

	isUntracked := false
	for _, it := range items {
		if it.Path == valid && it.Status == "untracked" {
			isUntracked = true
			break
		}
	}

	if isUntracked {
		// Safely delete untracked file or folder
		if err := os.RemoveAll(fullPath); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}

	// First try unstage if it was also staged
	_, _ = gitRun(ctx, rootDir, "reset", "HEAD", "--", valid)

	// Restore from HEAD / worktree
	_, err = gitRun(ctx, rootDir, "checkout", "--", valid)
	return err
}

// CommitChanges commits the staged changes with the provided commit message.
func (s *Service) CommitChanges(ctx context.Context, projectID uint, message string, worktreeID ...uint) (*GitCommitItem, error) {
	rootDir, err := s.workspaceRoot(projectID, worktreeID...)
	if err != nil {
		return nil, err
	}
	if !s.isGitDir(ctx, rootDir) {
		return nil, ErrNotGitRepo
	}

	cleanMsg := strings.TrimSpace(message)
	if cleanMsg == "" {
		return nil, ErrEmptyCommitMessage
	}

	if _, err := gitRun(ctx, rootDir, "commit", "-m", cleanMsg); err != nil {
		return nil, err
	}

	commits, err := s.GitCommits(ctx, projectID, 1, worktreeID...)
	if err != nil || len(commits) == 0 {
		return &GitCommitItem{Message: cleanMsg}, nil
	}

	return &commits[0], nil
}

// GitBranchesResult represents the branch list and current active branch.
type GitBranchesResult struct {
	Branches   []string                       `json:"branches"`
	Current    string                         `json:"current"`
	CheckedOut map[string]BranchCheckoutOwner `json:"checkedOut,omitempty"`
}

// ListBranches returns all local branches and the currently checked out branch.
func (s *Service) ListBranches(ctx context.Context, projectID uint, worktreeID ...uint) (*GitBranchesResult, error) {
	rootDir, err := s.workspaceRoot(projectID, worktreeID...)
	if err != nil {
		return nil, err
	}
	if !s.isGitDir(ctx, rootDir) {
		return nil, ErrNotGitRepo
	}

	out, err := gitRun(ctx, rootDir, "branch", "--list", "--no-color")
	if err != nil {
		return nil, err
	}

	result := &GitBranchesResult{
		Branches: make([]string, 0),
	}

	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		isCurrent := strings.HasPrefix(line, "* ")
		branchName := trimmed
		if isCurrent {
			branchName = strings.TrimSpace(strings.TrimPrefix(line, "* "))
			result.Current = branchName
		} else if strings.HasPrefix(line, "+ ") {
			branchName = strings.TrimSpace(strings.TrimPrefix(line, "+ "))
		}
		result.Branches = append(result.Branches, branchName)
	}

	if row, err := s.load(projectID); err == nil {
		if owners, ownerErr := s.listCheckedOutBranches(ctx, row.Path, projectID); ownerErr == nil && len(owners) > 0 {
			result.CheckedOut = owners
		}
	}

	return result, nil
}

// CheckoutBranch switches to an existing branch or creates and switches to a new one.
func (s *Service) CheckoutBranch(ctx context.Context, projectID uint, branch string, create bool, worktreeID ...uint) error {
	rootDir, err := s.workspaceRoot(projectID, worktreeID...)
	if err != nil {
		return err
	}
	if !s.isGitDir(ctx, rootDir) {
		return ErrNotGitRepo
	}

	cleanBranch := strings.TrimSpace(branch)
	if !validateBranchName(cleanBranch) {
		return ErrInvalidBranchName
	}

	if create {
		_, err = gitRun(ctx, rootDir, "checkout", "-b", cleanBranch)
	} else {
		_, err = gitRun(ctx, rootDir, "checkout", cleanBranch)
	}
	if err != nil {
		return err
	}
	// The worktree's stored branch is what the project settings list and the
	// session selector display; keep it in step with the checkout.
	if len(worktreeID) > 0 && worktreeID[0] != 0 {
		if updateErr := s.repo.UpdateWorktreeBranch(projectID, worktreeID[0], cleanBranch); updateErr != nil {
			return updateErr
		}
	}
	return nil
}
