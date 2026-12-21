package projects

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"devplatform/internal/app/paths"
	"devplatform/internal/transport/httpx"
)

const transferIdleTimeout = 60 * time.Second

// deadlineReadCloser advances the connection read deadline before each chunk read
// so large uploads (up to 1 GiB) are not killed by the server's fixed ReadTimeout
// while stalled clients still time out.
type deadlineReadCloser struct {
	rc *http.ResponseController
	io.ReadCloser
}

func (d *deadlineReadCloser) Read(p []byte) (int, error) {
	_ = d.rc.SetReadDeadline(time.Now().Add(transferIdleTimeout))
	return d.ReadCloser.Read(p)
}

// deadlineWriteAdvancer advances the connection write deadline on each chunk read
// before DataFromReader writes it, protecting large file downloads/previews from
// the server's fixed WriteTimeout.
type deadlineWriteAdvancer struct {
	rc *http.ResponseController
	io.ReadCloser
}

func (d *deadlineWriteAdvancer) Read(p []byte) (int, error) {
	_ = d.rc.SetWriteDeadline(time.Now().Add(transferIdleTimeout))
	return d.ReadCloser.Read(p)
}

// RegisterRoutes registers the project management routes under r. The caller
// must protect r with session authentication (auth.RequireSession); CSRF
// enforcement is installed globally by the platform router. If an uploadRouter
// is supplied, the multipart file upload route is registered on it (allowing a
// higher request-body limit); otherwise it is registered on r.
func (s *Service) RegisterRoutes(r gin.IRouter, uploadRouter ...gin.IRouter) {
	r.GET("/projects", s.handleList)
	r.GET("/projects/display-config", s.handleGetDisplayConfig)
	r.PUT("/projects/display-config", s.handleSetDisplayConfig)
	r.POST("/projects", s.handleRegister)
	r.POST("/projects/create", s.handleCreate)
	r.POST("/projects/:id/move", s.handleMove)
	r.POST("/projects/:id/rename", s.handleRename)
	r.POST("/projects/:id/name", s.handleUpdateName)
	r.PUT("/projects/:id/name", s.handleUpdateName)
	r.POST("/projects/:id/unregister", s.handleUnregister)
	r.GET("/projects/:id/git-info", s.handleGitInfo)
	r.GET("/projects/:id/worktrees", s.handleListWorktrees)
	r.POST("/projects/:id/worktrees", s.handleCreateWorktree)
	r.DELETE("/projects/:id/worktrees/:worktreeId", s.handleRemoveWorktree)
	r.GET("/projects/:id/files", s.handleSearchFiles)
	r.GET("/projects/:id/files/search-content", s.handleSearchFileContent)
	r.GET("/projects/:id/files/tree", s.handleFileTree)
	r.GET("/projects/:id/files/content", s.handleFileContent)
	r.PUT("/projects/:id/files/content", s.handleUpdateFileContent)
	r.GET("/projects/:id/files/raw", s.handleFileRaw)
	r.GET("/projects/:id/files/download", s.handleFileDownload)

	uploadR := r
	if len(uploadRouter) > 0 && uploadRouter[0] != nil {
		uploadR = uploadRouter[0]
	}
	uploadR.POST("/projects/:id/files/upload", s.handleFileUpload)

	r.DELETE("/projects/:id/files", s.handleFileDelete)
	r.POST("/projects/:id/files/preview-ticket", s.handleCreatePreviewTicket)
	r.GET("/projects/:id/git/status", s.handleGitStatus)
	r.GET("/projects/:id/git/commits", s.handleGitCommits)
	r.GET("/projects/:id/git/diff", s.handleGitDiff)
	r.POST("/projects/:id/git/stage", s.handleGitStage)
	r.POST("/projects/:id/git/unstage", s.handleGitUnstage)
	r.POST("/projects/:id/git/discard", s.handleGitDiscard)
	r.POST("/projects/:id/git/commit", s.handleGitCommit)
	r.GET("/projects/:id/git/branches", s.handleGitBranches)
	r.POST("/projects/:id/git/branches", s.handleGitCheckoutBranch)
}

// RegisterPreviewRoutes registers the static preview route that authenticates
// via the URL ticket instead of the session cookie, allowing sandboxed iframes
// to load nested assets cleanly under strict SameSite policies.
func (s *Service) RegisterPreviewRoutes(r gin.IRouter) {
	r.GET("/projects/:id/files/preview/:ticket/*filepath", s.handlePreviewFile)
}

// respondError stops the chain and writes a JSON error envelope.
func respondError(c *gin.Context, status int, code string) {
	httpx.RespondError(c, status, code)
}

// respondServiceError maps a service error to an HTTP status and error code.
func respondServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrProjectNotFound):
		respondError(c, http.StatusNotFound, "project_not_found")
	case errors.Is(err, ErrDirectoryMissing):
		respondError(c, http.StatusConflict, "directory_missing")
	case errors.Is(err, ErrNotDirectory):
		respondError(c, http.StatusBadRequest, "not_a_directory")
	case errors.Is(err, ErrTargetExists), errors.Is(err, ErrProjectExists):
		respondError(c, http.StatusConflict, "path_conflict")
	case errors.Is(err, ErrInvalidTarget):
		respondError(c, http.StatusBadRequest, "invalid_target")
	case errors.Is(err, ErrInvalidName):
		respondError(c, http.StatusBadRequest, "invalid_name")
	case errors.Is(err, ErrSystemProjectProtected):
		respondError(c, http.StatusForbidden, "system_project_protected")
	case errors.Is(err, ErrConfirmationMismatch):
		respondError(c, http.StatusBadRequest, "confirmation_mismatch")
	case errors.Is(err, ErrInstanceStop):
		respondError(c, http.StatusConflict, "instance_stop_failed")
	case errors.Is(err, paths.ErrInvalidPath), errors.Is(err, ErrPathChanged):
		respondError(c, http.StatusBadRequest, "invalid_target")
	case errors.Is(err, ErrFileNotFound):
		respondError(c, http.StatusNotFound, "file_not_found")
	case errors.Is(err, ErrPathEscaped):
		respondError(c, http.StatusBadRequest, "path_escaped")
	case errors.Is(err, ErrNotGitRoot):
		respondError(c, http.StatusBadRequest, "not_git_root")
	case errors.Is(err, ErrNotGitRepo):
		respondError(c, http.StatusBadRequest, "not_a_git_repo")
	case errors.Is(err, ErrWorktreeNotFound):
		respondError(c, http.StatusNotFound, "worktree_not_found")
	case errors.Is(err, ErrWorktreeExists):
		respondError(c, http.StatusConflict, "worktree_exists")
	case errors.Is(err, ErrWorktreeDirty):
		respondError(c, http.StatusConflict, "worktree_dirty")
	case errors.Is(err, ErrEmptyCommitMessage):
		respondError(c, http.StatusBadRequest, "empty_commit_message")
	case errors.Is(err, ErrInvalidBranchName):
		respondError(c, http.StatusBadRequest, "invalid_branch_name")
	case errors.Is(err, ErrInvalidCommitRef):
		respondError(c, http.StatusBadRequest, "invalid_commit_ref")
	case errors.Is(err, ErrCommitNotFound):
		respondError(c, http.StatusNotFound, "commit_not_found")
	case errors.Is(err, ErrBranchNotFound):
		respondError(c, http.StatusNotFound, "branch_not_found")
	case errors.Is(err, ErrBranchCheckedOut):
		httpx.RespondErrorWithMessage(c, http.StatusConflict, "branch_checked_out", strings.TrimPrefix(err.Error(), ErrBranchCheckedOut.Error()+": "))
	case errors.Is(err, ErrInvalidWorktreeMode):
		respondError(c, http.StatusBadRequest, "invalid_worktree_mode")
	case errors.Is(err, ErrGitOperationFailed):
		if detail, ok := strings.CutPrefix(err.Error(), ErrGitOperationFailed.Error()+": "); ok && strings.TrimSpace(detail) != "" {
			httpx.RespondErrorWithMessage(c, http.StatusBadRequest, "git_operation_failed", strings.TrimSpace(detail))
		} else {
			respondError(c, http.StatusBadRequest, "git_operation_failed")
		}
	case errors.Is(err, ErrRollbackFailed):
		respondError(c, http.StatusInternalServerError, "inconsistent_state")
	default:
		respondError(c, http.StatusInternalServerError, "server_error")
	}
}

// projectListResponse is the JSON body of GET /api/projects.
type projectListResponse struct {
	Projects []Project `json:"projects"`
}

// registerRequest is the JSON body of POST /api/projects.
type registerRequest struct {
	Path string `json:"path"`
}

// createRequest is the JSON body of POST /api/projects/create.
type createRequest struct {
	Parent string `json:"parent"`
	Name   string `json:"name"`
}

// moveRequest is the JSON body of POST /api/projects/{id}/move.
type moveRequest struct {
	Path        string `json:"path"`
	ConfirmName string `json:"confirmName"`
}

// renameRequest is the JSON body of POST /api/projects/{id}/rename.
type renameRequest struct {
	Name        string `json:"name"`
	ConfirmName string `json:"confirmName"`
}

// updateNameRequest is the JSON body of POST /api/projects/{id}/name.
type updateNameRequest struct {
	Name string `json:"name"`
}

// handleList returns all registered projects.
func (s *Service) handleList(c *gin.Context) {
	projects, err := s.List()
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, projectListResponse{Projects: projects})
}

// handleGetDisplayConfig returns the sidebar order and visibility configuration for projects.
func (s *Service) handleGetDisplayConfig(c *gin.Context) {
	cfg, err := s.GetDisplayConfig()
	if err != nil {
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.JSON(http.StatusOK, cfg)
}

// handleSetDisplayConfig updates the sidebar order and visibility configuration for projects.
func (s *Service) handleSetDisplayConfig(c *gin.Context) {
	var cfg DisplayConfig
	if err := c.ShouldBindJSON(&cfg); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	if err := s.SetDisplayConfig(cfg); err != nil {
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.JSON(http.StatusOK, cfg)
}

// handleRegister registers an existing directory under an authorized root.
func (s *Service) handleRegister(c *gin.Context) {
	var req registerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}

	project, err := s.Register(req.Path)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, project)
}

// handleCreate creates a new project directory under an authorized parent.
func (s *Service) handleCreate(c *gin.Context) {
	var req createRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}

	project, err := s.Create(req.Parent, req.Name)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, project)
}

// handleMove moves a project directory to an authorized destination.
func (s *Service) handleMove(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	var req moveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}

	project, err := s.Move(id, req.Path, req.ConfirmName)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, project)
}

// handleRename renames a project directory within its parent.
func (s *Service) handleRename(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	var req renameRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}

	project, err := s.Rename(id, req.Name, req.ConfirmName)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, project)
}

// handleUpdateName updates only the project's display name without modifying its filesystem directory.
func (s *Service) handleUpdateName(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	var req updateNameRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}

	project, err := s.UpdateName(id, req.Name)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, project)
}

// handleUnregister removes the project from the platform, stopping its live
// instances first. The directory on disk is never touched.
func (s *Service) handleUnregister(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	if err := s.Unregister(c.Request.Context(), id); err != nil {
		respondServiceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// handleGitInfo reports the git state of the project's directory. A directory
// that is not a git work tree reports isGit false rather than an error.
func (s *Service) handleGitInfo(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	info, err := s.GitInfo(c.Request.Context(), id, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, info)
}

// listWorktreesResponse is the JSON body of GET /api/projects/:id/worktrees.
type listWorktreesResponse struct {
	Worktrees []Worktree `json:"worktrees"`
}

// handleListWorktrees returns the project's registered git worktrees.
func (s *Service) handleListWorktrees(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	list, err := s.ListWorktrees(c.Request.Context(), id)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, listWorktreesResponse{Worktrees: list})
}

// handleCreateWorktree creates one git worktree with a new branch.
func (s *Service) handleCreateWorktree(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	var req CreateWorktreeInput
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	worktree, err := s.CreateWorktree(c.Request.Context(), id, req)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, worktree)
}

// handleRemoveWorktree stops the worktree's instances, removes its directory
// through git and drops the platform record. When ?deleteBranch=true is passed,
// it attempts a safe `git branch -d` on the recorded branch and returns a 200
// JSON result reporting whether the branch was deleted or kept.
func (s *Service) handleRemoveWorktree(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := worktreeIDParam(c)
	if !ok {
		return
	}
	rawDelete := strings.TrimSpace(c.Query("deleteBranch"))
	deleteBranch := rawDelete == "true" || rawDelete == "1"
	result, err := s.RemoveWorktreeWithOptions(c.Request.Context(), id, worktreeID, deleteBranch)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	if deleteBranch {
		c.JSON(http.StatusOK, result)
		return
	}
	c.Status(http.StatusNoContent)
}

// filesResponse is the JSON body of GET /api/projects/:id/files.
type filesResponse struct {
	Files []FileItem `json:"files"`
}

// searchContentResponse is the JSON body of GET /api/projects/:id/files/search-content.
type searchContentResponse struct {
	Matches []FileContentMatch `json:"matches"`
}

// handleSearchFileContent searches occurrences of query pattern in project workspace files.
func (s *Service) handleSearchFileContent(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	query := c.Query("q")
	limit := 50
	if limitStr := c.Query("limit"); limitStr != "" {
		if parsed, err := strconv.Atoi(limitStr); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	// Optional extension filter, e.g. exts=.go,.ts (also accepts "*.go" / bare
	// "go" tokens); empty means search every text file.
	var exts []string
	if raw := c.Query("exts"); raw != "" {
		exts = []string{raw}
	}

	matches, err := s.SearchFileContent(c.Request.Context(), id, query, limit, exts, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, searchContentResponse{Matches: matches})
}

// handleSearchFiles searches files and directories inside the project workspace.
func (s *Service) handleSearchFiles(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	query := c.Query("q")
	limit := 50
	if limitStr := c.Query("limit"); limitStr != "" {
		if parsed, err := strconv.Atoi(limitStr); err == nil && parsed > 0 {
			limit = parsed
		}
	}

	files, err := s.SearchFiles(c.Request.Context(), id, query, limit, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, filesResponse{Files: files})
}

// projectID parses the :id path parameter, writing a 400 on malformed input.
func projectID(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return 0, false
	}
	return uint(id), true
}

// worktreeIDParam parses the :worktreeId path parameter.
func worktreeIDParam(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("worktreeId"), 10, 64)
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return 0, false
	}
	return uint(id), true
}

// optionalWorktreeID parses the optional worktreeId query parameter. Absent or
// zero means the project's main working directory.
func optionalWorktreeID(c *gin.Context) (uint, bool) {
	raw := strings.TrimSpace(c.Query("worktreeId"))
	if raw == "" || raw == "0" {
		return 0, true
	}
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return 0, false
	}
	return uint(id), true
}

// handleFileTree returns the directory tree of the project workspace.
// By default or with ?path=<dir>, it returns direct children for lazy loading.
// Pass ?all=true or ?recursive=true to retrieve the full recursive tree.
func (s *Service) handleFileTree(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}

	if c.Query("all") == "true" || c.Query("recursive") == "true" {
		tree, err := s.GetFileTree(c.Request.Context(), id, worktreeID)
		if err != nil {
			respondServiceError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"tree": tree})
		return
	}

	subPath := c.Query("path")
	tree, err := s.GetFileTreeShallow(c.Request.Context(), id, subPath, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	if tree == nil {
		tree = []FileTreeNode{}
	}
	c.JSON(http.StatusOK, gin.H{"tree": tree})
}

// handleFileContent returns the inspected file content and metadata.
func (s *Service) handleFileContent(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	filePath := c.Query("path")
	if filePath == "" {
		respondError(c, http.StatusBadRequest, "missing_path")
		return
	}
	resp, err := s.ReadFileContent(c.Request.Context(), id, filePath, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

type updateFileContentRequest struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// handleUpdateFileContent updates an existing text file inside the project workspace.
func (s *Service) handleUpdateFileContent(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	var req updateFileContentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_payload")
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		respondError(c, http.StatusBadRequest, "missing_path")
		return
	}
	resp, err := s.WriteFileContent(c.Request.Context(), id, req.Path, req.Content, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

// handleFileRaw streams the raw bytes of the requested file (images/media).
func (s *Service) handleFileRaw(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	filePath := c.Query("path")
	if filePath == "" {
		respondError(c, http.StatusBadRequest, "missing_path")
		return
	}
	reader, mimeType, size, err := s.ReadFileRaw(c.Request.Context(), id, filePath, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	defer reader.Close()
	rc := http.NewResponseController(c.Writer)
	_ = rc.SetWriteDeadline(time.Now().Add(transferIdleTimeout))
	c.DataFromReader(http.StatusOK, size, mimeType, &deadlineWriteAdvancer{rc: rc, ReadCloser: reader}, nil)
}

// handleFileDownload streams the file content with attachment disposition for browser downloading.
func (s *Service) handleFileDownload(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	filePath := c.Query("path")
	if filePath == "" {
		respondError(c, http.StatusBadRequest, "missing_path")
		return
	}
	reader, mimeType, size, err := s.ReadFileRaw(c.Request.Context(), id, filePath, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	defer reader.Close()

	rc := http.NewResponseController(c.Writer)
	_ = rc.SetWriteDeadline(time.Now().Add(transferIdleTimeout))
	filename := filepath.Base(filepath.Clean(filePath))
	c.Header("Content-Disposition", "attachment; filename="+strconv.Quote(filename))
	c.DataFromReader(http.StatusOK, size, mimeType, &deadlineWriteAdvancer{rc: rc, ReadCloser: reader}, nil)
}

// handleFileUpload receives multipart file uploads and writes them into the project.
func (s *Service) handleFileUpload(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	targetDir := c.Query("path")

	rc := http.NewResponseController(c.Writer)
	_ = rc.SetReadDeadline(time.Now().Add(transferIdleTimeout))
	_ = rc.SetWriteDeadline(time.Now().Add(transferIdleTimeout))
	if c.Request.Body != nil {
		c.Request.Body = &deadlineReadCloser{rc: rc, ReadCloser: c.Request.Body}
	}

	form, err := c.MultipartForm()
	if err != nil {
		// Fallback to single FormFile
		fh, fErr := c.FormFile("file")
		if fErr != nil {
			respondError(c, http.StatusBadRequest, "invalid_upload_payload")
			return
		}
		f, openErr := fh.Open()
		if openErr != nil {
			respondError(c, http.StatusInternalServerError, "open_file_failed")
			return
		}
		defer f.Close()

		savedPath, saveErr := s.UploadFile(c.Request.Context(), id, targetDir, fh.Filename, f, worktreeID)
		if saveErr != nil {
			respondServiceError(c, saveErr)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "uploaded": []string{savedPath}})
		return
	}

	files := form.File["file"]
	if len(files) == 0 {
		files = form.File["files"]
	}
	if len(files) == 0 {
		respondError(c, http.StatusBadRequest, "missing_upload_file")
		return
	}

	var uploadedPaths []string
	for _, fh := range files {
		f, openErr := fh.Open()
		if openErr != nil {
			respondError(c, http.StatusInternalServerError, "open_file_failed")
			return
		}
		savedPath, saveErr := s.UploadFile(c.Request.Context(), id, targetDir, fh.Filename, f, worktreeID)
		_ = f.Close()
		if saveErr != nil {
			respondServiceError(c, saveErr)
			return
		}
		uploadedPaths = append(uploadedPaths, savedPath)
	}

	c.JSON(http.StatusOK, gin.H{"ok": true, "uploaded": uploadedPaths})
}

// handleFileDelete removes a file or directory inside the project.
func (s *Service) handleFileDelete(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	filePath := c.Query("path")
	if filePath == "" {
		respondError(c, http.StatusBadRequest, "missing_path")
		return
	}

	if err := s.DeletePath(c.Request.Context(), id, filePath, worktreeID); err != nil {
		respondServiceError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// handleCreatePreviewTicket issues a short-lived random ticket for previewing files in sandboxed iframes.
func (s *Service) handleCreatePreviewTicket(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	ticket, err := s.CreatePreviewTicket(c.Request.Context(), id, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ticket": ticket})
}

// handlePreviewFile streams workspace files identified by a valid preview ticket and wildcard relative path.
func (s *Service) handlePreviewFile(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	ticket := c.Param("ticket")
	worktreeID, ok := s.PreviewTicketScope(ticket, id)
	if !ok {
		respondError(c, http.StatusForbidden, "invalid_preview_ticket")
		return
	}

	rawPath := c.Param("filepath")
	// The route always hands over a leading "/" (catch-all parameter). Only that one
	// separator is trimmed: a path that still starts with "/" after the trim is a
	// server-absolute path living outside the workspace (an agent scratch file, a /tmp
	// artifact), which resolveProjectSafePath resolves through its external allowlist.
	// The frontend encodes that marker as %2F, so /preview/<ticket>/%2Ftmp/a.html
	// arrives here as "//tmp/a.html" and resolves as "/tmp/a.html".
	relPath := strings.TrimPrefix(rawPath, "/")
	if relPath == "" {
		respondError(c, http.StatusBadRequest, "missing_path")
		return
	}

	reader, mimeType, size, err := s.ReadFileRaw(c.Request.Context(), id, relPath, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	defer reader.Close()

	rc := http.NewResponseController(c.Writer)
	_ = rc.SetWriteDeadline(time.Now().Add(transferIdleTimeout))
	// Enforce CSP sandbox and prevent MIME-sniffing
	c.Header("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-modals;")
	c.Header("X-Content-Type-Options", "nosniff")
	c.DataFromReader(http.StatusOK, size, mimeType, &deadlineWriteAdvancer{rc: rc, ReadCloser: reader}, nil)
}

// handleGitStatus returns the list of changed files in the git workspace (or a specific commit).
func (s *Service) handleGitStatus(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	commitRef := c.Query("commit")
	items, err := s.GitStatusWithRef(c.Request.Context(), id, commitRef, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"changes": items})
}

// commitsResponse is the JSON envelope for GET /api/projects/:id/git/commits.
type commitsResponse struct {
	Commits []GitCommitItem `json:"commits"`
}

// handleGitCommits returns the recent commits of the project's git repository.
func (s *Service) handleGitCommits(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	limit := 20
	if limitStr := c.Query("limit"); limitStr != "" {
		if parsed, err := strconv.Atoi(limitStr); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	commits, err := s.GitCommits(c.Request.Context(), id, limit, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, commitsResponse{Commits: commits})
}

// handleGitDiff returns the unified diff and change stats for a single file.
func (s *Service) handleGitDiff(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	filePath := c.Query("path")
	if filePath == "" {
		respondError(c, http.StatusBadRequest, "missing_path")
		return
	}
	commitRef := c.Query("commit")
	diff, err := s.GitFileDiff(c.Request.Context(), id, filePath, commitRef, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, diff)
}

type gitPathsRequest struct {
	Paths []string `json:"paths"`
}

type gitDiscardRequest struct {
	Path string `json:"path"`
}

type gitCommitRequest struct {
	Message string `json:"message"`
}

type gitCheckoutRequest struct {
	Branch string `json:"branch"`
	Create bool   `json:"create"`
}

// handleGitStage stages one or more files in the git workspace.
func (s *Service) handleGitStage(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	var req gitPathsRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	if err := s.StageFiles(c.Request.Context(), id, req.Paths, worktreeID); err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// handleGitUnstage unstages one or more files in the git workspace.
func (s *Service) handleGitUnstage(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	var req gitPathsRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	if err := s.UnstageFiles(c.Request.Context(), id, req.Paths, worktreeID); err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// handleGitDiscard discards working tree changes for a specific file.
func (s *Service) handleGitDiscard(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	var req gitDiscardRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		respondError(c, http.StatusBadRequest, "missing_path")
		return
	}
	if err := s.DiscardFileChanges(c.Request.Context(), id, req.Path, worktreeID); err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// handleGitCommit creates a git commit with staged changes.
func (s *Service) handleGitCommit(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	var req gitCommitRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	commit, err := s.CommitChanges(c.Request.Context(), id, req.Message, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, commit)
}

// handleGitBranches returns all local branches and the active branch.
func (s *Service) handleGitBranches(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	result, err := s.ListBranches(c.Request.Context(), id, worktreeID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// handleGitCheckoutBranch switches branch or creates a new branch.
func (s *Service) handleGitCheckoutBranch(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	worktreeID, ok := optionalWorktreeID(c)
	if !ok {
		return
	}
	var req gitCheckoutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	if strings.TrimSpace(req.Branch) == "" {
		respondError(c, http.StatusBadRequest, "invalid_branch_name")
		return
	}
	if err := s.CheckoutBranch(c.Request.Context(), id, req.Branch, req.Create, worktreeID); err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
