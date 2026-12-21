package projects

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// initGitRepo creates a git repository with one commit and returns its
// canonical directory.
func initGitRepo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	runGit(t, dir, "init")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-m", "initial")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestProjectIsGitFlag(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	gitDir := initGitRepo(t)
	plainDir := t.TempDir()

	gitProject, err := svc.Register(gitDir)
	if err != nil {
		t.Fatalf("Register git: %v", err)
	}
	if !gitProject.IsGit {
		t.Fatal("git project IsGit = false, want true")
	}
	plainProject, err := svc.Register(plainDir)
	if err != nil {
		t.Fatalf("Register plain: %v", err)
	}
	if plainProject.IsGit {
		t.Fatal("plain project IsGit = true, want false")
	}
	list, err := svc.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, project := range list {
		if project.ID == gitProject.ID && !project.IsGit {
			t.Fatal("List lost the git flag")
		}
		if project.ID == plainProject.ID && project.IsGit {
			t.Fatal("List invented a git flag")
		}
	}
}

func TestCreateWorktreeDefaultPathAndList(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	repo := initGitRepo(t)
	project, err := svc.Register(repo)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	worktree, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Branch: "feature/login",
	})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	if worktree.Branch != "feature/login" {
		t.Fatalf("branch = %q, want feature/login", worktree.Branch)
	}
	wantParent := filepath.Join(filepath.Dir(repo), filepath.Base(repo)+"-worktrees")
	if !pathWithin(wantParent, worktree.Path) {
		t.Fatalf("path = %q, want under %q", worktree.Path, wantParent)
	}
	if !directoryExists(worktree.Path) {
		t.Fatalf("worktree directory %q missing", worktree.Path)
	}
	if got := runGit(t, worktree.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature/login" {
		t.Fatalf("worktree branch = %q, want feature/login", got)
	}

	list, err := svc.ListWorktrees(context.Background(), project.ID)
	if err != nil {
		t.Fatalf("ListWorktrees: %v", err)
	}
	if len(list) != 1 || list[0].ID != worktree.ID || !list[0].Available {
		t.Fatalf("ListWorktrees = %+v", list)
	}

	resolved, err := svc.ResolveWorktreeDirectory(project.ID, worktree.ID)
	if err != nil {
		t.Fatalf("ResolveWorktreeDirectory: %v", err)
	}
	if resolved != worktree.Path {
		t.Fatalf("resolved = %q, want %q", resolved, worktree.Path)
	}
}

func TestCreateWorktreeCustomPathAndValidation(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	repo := initGitRepo(t)
	project, err := svc.Register(repo)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	custom := filepath.Join(t.TempDir(), "custom-worktree")
	worktree, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Branch: "feature/custom",
		Path:   custom,
	})
	if err != nil {
		t.Fatalf("CreateWorktree custom: %v", err)
	}
	if worktree.Path != custom {
		t.Fatalf("path = %q, want %q", worktree.Path, custom)
	}

	if _, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Branch: "feature/custom",
	}); !errors.Is(err, ErrWorktreeExists) && !errors.Is(err, ErrGitOperationFailed) {
		t.Fatalf("duplicate branch error = %v", err)
	}

	if _, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Branch: "feature/inside",
		Path:   filepath.Join(repo, "nested-worktree"),
	}); !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("inside-project target error = %v, want ErrInvalidTarget", err)
	}

	if _, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Branch: "feature/x",
		Path:   filepath.Join(repo, "..", filepath.Base(repo), "inside-again"),
	}); !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("normalized inside target error = %v, want ErrInvalidTarget", err)
	}
}

func TestCreateWorktreeRejectsNonGitProject(t *testing.T) {
	svc, _, root, _ := newTestService(t)
	project, err := svc.Register(root)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if _, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Branch: "feature/x",
	}); !errors.Is(err, ErrNotGitRepo) {
		t.Fatalf("error = %v, want ErrNotGitRepo", err)
	}
}

// TestCreateWorktreeRejectsRepositorySubdirectory locks the distinction between
// "this directory is not a repository" and "this directory is inside a
// repository but is not its top level". The two need different fixes, so they
// must not share one error code.
func TestCreateWorktreeRejectsRepositorySubdirectory(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	repo := initGitRepo(t)
	sub := filepath.Join(repo, "service", "api")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sub, "main.go"), []byte("package api\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-m", "add subdirectory")

	project, err := svc.Register(sub)
	if err != nil {
		t.Fatalf("Register subdirectory: %v", err)
	}
	_, err = svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{Branch: "feature/x"})
	if !errors.Is(err, ErrNotGitRoot) {
		t.Fatalf("error = %v, want ErrNotGitRoot", err)
	}
	if errors.Is(err, ErrNotGitRepo) {
		t.Fatalf("error %v must not also report ErrNotGitRepo: the two need different fixes", err)
	}
}

// TestCreateWorktreeAcceptsRootReachedThroughSymlink guards the check behind the
// Windows regression: the root test once compared `rev-parse --show-toplevel`
// against the stored project path, so any form difference rejected a genuine
// repository root as not_a_git_repo — on Windows git's forward slashes against
// the stored backslash form, here a stored path that reaches the repository
// through a symlink while git reports the physical directory. Whether the
// probed directory is the root must depend on git's own answer about that
// directory and on no path string comparison.
func TestCreateWorktreeAcceptsRootReachedThroughSymlink(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	repo := initGitRepo(t)
	project, err := svc.Register(repo)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	// Rearrange the filesystem behind the platform's back: the registered path
	// becomes a symlink, so git's toplevel is a different string than the record.
	outer, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	physical := filepath.Join(outer, "physical-repo")
	if err := os.Rename(repo, physical); err != nil {
		t.Fatalf("rename repository: %v", err)
	}
	if err := os.Symlink(physical, repo); err != nil {
		t.Fatalf("symlink registered path: %v", err)
	}
	if top := runGit(t, repo, "rev-parse", "--show-toplevel"); top == repo {
		t.Fatalf("test setup: toplevel %q still equals the registered path, symlink case not exercised", top)
	}
	if prefix := runGit(t, repo, "rev-parse", "--show-prefix"); prefix != "" {
		t.Fatalf("test setup: show-prefix = %q, want empty", prefix)
	}

	worktree, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Branch: "feature/via-symlink",
	})
	if err != nil {
		t.Fatalf("CreateWorktree on a root git reports under another form: %v", err)
	}
	if worktree.Branch != "feature/via-symlink" {
		t.Fatalf("branch = %q, want feature/via-symlink", worktree.Branch)
	}
	if !directoryExists(worktree.Path) {
		t.Fatalf("worktree directory %q was not created", worktree.Path)
	}
	if top := runGit(t, worktree.Path, "rev-parse", "--show-prefix"); top != "" {
		t.Fatalf("created worktree is not a work tree root: show-prefix = %q", top)
	}
}

func TestRemoveWorktreeRefusesDirtyAndKeepsBranch(t *testing.T) {
	svc, _, _, stopper := newTestService(t)
	repo := initGitRepo(t)
	project, err := svc.Register(repo)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	worktree, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Branch: "feature/remove",
	})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}

	if err := os.WriteFile(filepath.Join(worktree.Path, "dirty.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write dirty file: %v", err)
	}
	if err := svc.RemoveWorktree(context.Background(), project.ID, worktree.ID); !errors.Is(err, ErrWorktreeDirty) {
		t.Fatalf("dirty remove error = %v, want ErrWorktreeDirty", err)
	}
	if len(stopper.stopCalls()) != 0 {
		t.Fatal("dirty removal stopped instances before refusing")
	}

	if err := os.Remove(filepath.Join(worktree.Path, "dirty.txt")); err != nil {
		t.Fatalf("remove dirty file: %v", err)
	}
	if err := svc.RemoveWorktree(context.Background(), project.ID, worktree.ID); err != nil {
		t.Fatalf("RemoveWorktree: %v", err)
	}
	if directoryExists(worktree.Path) {
		t.Fatal("worktree directory still exists")
	}
	if list, _ := svc.ListWorktrees(context.Background(), project.ID); len(list) != 0 {
		t.Fatalf("worktree record survived removal: %+v", list)
	}
	// The branch is deliberately preserved.
	if got := runGit(t, repo, "branch", "--list", "feature/remove"); got == "" {
		t.Fatal("branch was deleted with the worktree")
	}
}

func TestWorkspaceScopeSeparatesWorktreeFilesAndGit(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	repo := initGitRepo(t)
	project, err := svc.Register(repo)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	worktree, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Branch: "feature/scope",
	})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(worktree.Path, "only-in-worktree.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write worktree file: %v", err)
	}

	mainFiles, err := svc.SearchFiles(context.Background(), project.ID, "only-in-worktree", 50)
	if err != nil {
		t.Fatalf("SearchFiles main: %v", err)
	}
	if len(mainFiles) != 0 {
		t.Fatalf("main checkout saw worktree file: %+v", mainFiles)
	}
	wtFiles, err := svc.SearchFiles(context.Background(), project.ID, "only-in-worktree", 50, worktree.ID)
	if err != nil {
		t.Fatalf("SearchFiles worktree: %v", err)
	}
	if len(wtFiles) != 1 || wtFiles[0].Path != "only-in-worktree.txt" {
		t.Fatalf("worktree files = %+v", wtFiles)
	}

	mainStatus, err := svc.GitStatus(context.Background(), project.ID)
	if err != nil {
		t.Fatalf("GitStatus main: %v", err)
	}
	for _, item := range mainStatus {
		if item.Path == "only-in-worktree.txt" {
			t.Fatal("main git status saw the worktree's untracked file")
		}
	}
	wtStatus, err := svc.GitStatus(context.Background(), project.ID, worktree.ID)
	if err != nil {
		t.Fatalf("GitStatus worktree: %v", err)
	}
	found := false
	for _, item := range wtStatus {
		if item.Path == "only-in-worktree.txt" && item.Status == "untracked" {
			found = true
		}
	}
	if !found {
		t.Fatalf("worktree git status = %+v, want untracked only-in-worktree.txt", wtStatus)
	}

	info, err := svc.GitInfo(context.Background(), project.ID, worktree.ID)
	if err != nil {
		t.Fatalf("GitInfo worktree: %v", err)
	}
	if !info.IsGit || info.Branch != "feature/scope" {
		t.Fatalf("GitInfo worktree = %+v", info)
	}
}

func TestWorktreeScopeRejectsAnotherProjectsWorktree(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	repoA := initGitRepo(t)
	repoB := initGitRepo(t)
	projectA, err := svc.Register(repoA)
	if err != nil {
		t.Fatalf("Register A: %v", err)
	}
	projectB, err := svc.Register(repoB)
	if err != nil {
		t.Fatalf("Register B: %v", err)
	}
	worktree, err := svc.CreateWorktree(context.Background(), projectA.ID, CreateWorktreeInput{
		Branch: "feature/a",
	})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}

	if _, err := svc.ResolveWorktreeDirectory(projectB.ID, worktree.ID); !errors.Is(err, ErrWorktreeNotFound) {
		t.Fatalf("cross-project resolve error = %v, want ErrWorktreeNotFound", err)
	}
	if _, err := svc.SearchFiles(context.Background(), projectB.ID, "", 50, worktree.ID); !errors.Is(err, ErrWorktreeNotFound) {
		t.Fatalf("cross-project scope error = %v, want ErrWorktreeNotFound", err)
	}
}

func TestCreateWorktreeWithCommitID(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	repo := initGitRepo(t)

	// Make a second commit so we have two distinct commits
	file2 := filepath.Join(repo, "second.txt")
	if err := os.WriteFile(file2, []byte("second"), 0o644); err != nil {
		t.Fatalf("write second.txt: %v", err)
	}
	runGit(t, repo, "add", "second.txt")
	runGit(t, repo, "commit", "-m", "second commit")

	firstCommit := runGit(t, repo, "rev-parse", "HEAD~1")
	firstShort := runGit(t, repo, "rev-parse", "--short", "HEAD~1")

	project, err := svc.Register(repo)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	// 1. Create worktree specifying Commit and explicit branch
	wt1, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Branch: "feature/from-commit-1",
		Commit: firstCommit,
	})
	if err != nil {
		t.Fatalf("CreateWorktree with explicit branch and commit: %v", err)
	}
	if wt1.Branch != "feature/from-commit-1" {
		t.Errorf("Branch = %q, want feature/from-commit-1", wt1.Branch)
	}
	if wt1.BaseBranch != firstShort {
		t.Errorf("BaseBranch = %q, want %q", wt1.BaseBranch, firstShort)
	}
	// In wt1, second.txt should NOT exist because it was created from firstCommit
	if _, err := os.Stat(filepath.Join(wt1.Path, "second.txt")); !os.IsNotExist(err) {
		t.Errorf("second.txt unexpectedly exists in worktree created from first commit")
	}

	// 2. Create worktree specifying Commit with empty branch (should auto-derive wt-<shortHash>)
	wt2, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Commit: firstCommit,
	})
	if err != nil {
		t.Fatalf("CreateWorktree with auto-derived branch: %v", err)
	}
	wantDerived := "wt-" + firstShort
	if wt2.Branch != wantDerived {
		t.Errorf("Auto-derived Branch = %q, want %q", wt2.Branch, wantDerived)
	}

	// 3. Reject invalid commit ref
	if _, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Commit: "../illegal-ref",
	}); !errors.Is(err, ErrInvalidCommitRef) {
		t.Errorf("expected ErrInvalidCommitRef, got %v", err)
	}

	// 4. Reject non-existent commit
	if _, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Commit: "0000000000000000000000000000000000000000",
	}); !errors.Is(err, ErrCommitNotFound) {
		t.Errorf("expected ErrCommitNotFound, got %v", err)
	}

	// 5. Compatible: passing commit ID in BaseBranch should also work
	wt3, err := svc.CreateWorktree(context.Background(), project.ID, CreateWorktreeInput{
		Branch:     "feature/from-base-branch-commit",
		BaseBranch: firstCommit,
	})
	if err != nil {
		t.Fatalf("CreateWorktree with commit in BaseBranch: %v", err)
	}
	if wt3.BaseBranch != firstShort {
		t.Errorf("wt3 BaseBranch = %q, want %q", wt3.BaseBranch, firstShort)
	}
}

func TestCreateWorktreeWithUnicodeBranchNames(t *testing.T) {
	if !gitAvailable() {
		t.Skip("git CLI unavailable")
	}
	svc, _, _, _ := newTestService(t)
	repo := initGitRepo(t)
	project, err := svc.Register(repo)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	ctx := context.Background()

	first, err := svc.CreateWorktree(ctx, project.ID, CreateWorktreeInput{Branch: "测试分支"})
	if err != nil {
		t.Fatalf("CreateWorktree(测试分支): %v", err)
	}
	if first.Branch != "测试分支" {
		t.Errorf("Branch = %q, want 测试分支", first.Branch)
	}
	if !directoryExists(first.Path) {
		t.Errorf("worktree directory %q missing", first.Path)
	}
	if got := runGit(t, first.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "测试分支" {
		t.Errorf("checked-out branch = %q, want 测试分支", got)
	}

	// A second Chinese branch must not collapse onto the first directory: the
	// old slug rule mapped every CJK character to "-", which surfaced the second
	// attempt as a misleading worktree_exists.
	second, err := svc.CreateWorktree(ctx, project.ID, CreateWorktreeInput{Branch: "另一分支"})
	if err != nil {
		t.Fatalf("CreateWorktree(另一分支): %v", err)
	}
	if second.Path == first.Path {
		t.Fatalf("both worktrees resolved to %q", second.Path)
	}

	// Basing a new worktree on a Unicode branch is equally legal.
	fromUnicode, err := svc.CreateWorktree(ctx, project.ID, CreateWorktreeInput{
		Branch:     "feature/from-unicode",
		BaseBranch: "测试分支",
	})
	if err != nil {
		t.Fatalf("CreateWorktree based on 测试分支: %v", err)
	}
	if fromUnicode.BaseBranch != "测试分支" {
		t.Errorf("BaseBranch = %q, want 测试分支", fromUnicode.BaseBranch)
	}

	// ASCII branches keep their historical directory byte for byte, so existing
	// worktrees are unaffected by the Unicode support.
	if got := worktreeSlug("feature/login"); got != "feature-login" {
		t.Errorf("worktreeSlug(feature/login) = %q, want feature-login", got)
	}
	if got := worktreeSlug("测试分支"); !strings.HasPrefix(got, "测试分支-") || len(got) != len("测试分支-")+6 {
		t.Errorf("worktreeSlug(测试分支) = %q, want the readable stem plus a 6-char digest suffix", got)
	}
	if worktreeSlug("测试分支") == worktreeSlug("另一分支") {
		t.Error("distinct Unicode branches collapsed to one directory")
	}
	// A slug that leaves the historical shape always carries the digest, so the
	// directory stays a function of the exact branch name.
	if got := worktreeSlug("feature/中文/sub"); !strings.HasPrefix(got, "feature-中文-sub-") {
		t.Errorf("worktreeSlug(feature/中文/sub) = %q, want the readable stem with separators", got)
	}
	if len(worktreeSlug("测试"+strings.Repeat("分支", 80))) > 120 {
		t.Errorf("worktreeSlug exceeded the 120-byte budget: %q", worktreeSlug("测试"+strings.Repeat("分支", 80)))
	}
	if got := worktreeSlug(strings.Repeat("分", 200)); len(got) > 120 || strings.HasSuffix(got, "-") {
		t.Errorf("clipped slug = %q, want at most 120 bytes and no dangling separator", got)
	}

	// Leading `-` is refused up front so git never parses it as a flag.
	if _, err := svc.CreateWorktree(ctx, project.ID, CreateWorktreeInput{Branch: "-oops"}); !errors.Is(err, ErrInvalidBranchName) {
		t.Fatalf("CreateWorktree(-oops) = %v, want ErrInvalidBranchName", err)
	}

	// Names git rejects fail in git itself and clean up any target directory.
	if _, err := svc.CreateWorktree(ctx, project.ID, CreateWorktreeInput{Branch: "bad branch"}); !errors.Is(err, ErrGitOperationFailed) {
		t.Fatalf("CreateWorktree(bad branch) = %v, want ErrGitOperationFailed", err)
	}
}

func TestCreateWorktreeExistingBranchAndOccupancy(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	ctx := context.Background()
	repo := initGitRepo(t)
	project, err := svc.Register(repo)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	// Create a local branch that is not checked out anywhere.
	runGit(t, repo, "branch", "feature/existing")

	// External worktree on a separate branch.
	runGit(t, repo, "branch", "feature/external")
	extDir := filepath.Join(filepath.Dir(repo), "ext-wt")
	runGit(t, repo, "worktree", "add", extDir, "feature/external")

	mainBranch := runGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD")

	// Checking out an existing free branch succeeds.
	wt, err := svc.CreateWorktree(ctx, project.ID, CreateWorktreeInput{
		Mode:   WorktreeCreateModeExisting,
		Branch: "feature/existing",
	})
	if err != nil {
		t.Fatalf("CreateWorktree existing: %v", err)
	}
	if wt.Branch != "feature/existing" {
		t.Fatalf("wt.Branch = %q, want feature/existing", wt.Branch)
	}

	// Checking out a branch already in main/managed/external fails with ErrBranchCheckedOut.
	for _, taken := range []string{mainBranch, "feature/existing", "feature/external"} {
		if _, err := svc.CreateWorktree(ctx, project.ID, CreateWorktreeInput{
			Mode:   WorktreeCreateModeExisting,
			Branch: taken,
		}); !errors.Is(err, ErrBranchCheckedOut) {
			t.Fatalf("CreateWorktree existing(%s) = %v, want ErrBranchCheckedOut", taken, err)
		}
	}

	// Missing local branch fails with ErrBranchNotFound.
	if _, err := svc.CreateWorktree(ctx, project.ID, CreateWorktreeInput{
		Mode:   WorktreeCreateModeExisting,
		Branch: "does/not-exist",
	}); !errors.Is(err, ErrBranchNotFound) {
		t.Fatalf("CreateWorktree existing(missing) = %v, want ErrBranchNotFound", err)
	}

	// ListBranches classifies owners accurately.
	branches, err := svc.ListBranches(ctx, project.ID)
	if err != nil {
		t.Fatalf("ListBranches: %v", err)
	}
	if branches.CheckedOut[mainBranch].Kind != "main" {
		t.Fatalf("main owner = %+v, want kind=main", branches.CheckedOut[mainBranch])
	}
	if branches.CheckedOut["feature/existing"].Kind != "managed" || branches.CheckedOut["feature/existing"].WorktreeID != wt.ID {
		t.Fatalf("managed owner = %+v, want kind=managed id=%d", branches.CheckedOut["feature/existing"], wt.ID)
	}
	if branches.CheckedOut["feature/external"].Kind != "external" {
		t.Fatalf("external owner = %+v, want kind=external", branches.CheckedOut["feature/external"])
	}
}

func TestRemoveWorktreeWithDeleteBranchSafeSemantics(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	ctx := context.Background()
	repo := initGitRepo(t)
	project, err := svc.Register(repo)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	// Case 1: unmerged commit -> worktree removed, branch kept (partial success).
	wtUnmerged, err := svc.CreateWorktree(ctx, project.ID, CreateWorktreeInput{
		Branch: "feature/unmerged",
	})
	if err != nil {
		t.Fatalf("CreateWorktree unmerged: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wtUnmerged.Path, "unmerged.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	runGit(t, wtUnmerged.Path, "add", "unmerged.txt")
	runGit(t, wtUnmerged.Path, "commit", "-m", "unmerged commit")

	res, err := svc.RemoveWorktreeWithOptions(ctx, project.ID, wtUnmerged.ID, true)
	if err != nil {
		t.Fatalf("RemoveWorktreeWithOptions(unmerged): %v", err)
	}
	if !res.Removed || res.BranchDeleted || res.BranchError != "branch_not_merged" {
		t.Fatalf("unexpected unmerged result: %+v", res)
	}
	if got := runGit(t, repo, "branch", "--list", "feature/unmerged"); got == "" {
		t.Fatal("unmerged branch should have been kept")
	}

	// Case 2: merged branch -> both worktree and branch removed.
	wtMerged, err := svc.CreateWorktree(ctx, project.ID, CreateWorktreeInput{
		Branch: "feature/merged",
	})
	if err != nil {
		t.Fatalf("CreateWorktree merged: %v", err)
	}
	resMerged, err := svc.RemoveWorktreeWithOptions(ctx, project.ID, wtMerged.ID, true)
	if err != nil {
		t.Fatalf("RemoveWorktreeWithOptions(merged): %v", err)
	}
	if !resMerged.Removed || !resMerged.BranchDeleted {
		t.Fatalf("unexpected merged result: %+v", resMerged)
	}
	if got := runGit(t, repo, "branch", "--list", "feature/merged"); got != "" {
		t.Fatalf("merged branch still exists: %q", got)
	}
}
