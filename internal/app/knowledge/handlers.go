package knowledge

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"devplatform/internal/transport/httpx"
)

// RegisterRoutes mounts knowledge base endpoints under the authenticated API group.
func (s *Service) RegisterRoutes(r gin.IRouter) {
	kb := r.Group("/knowledge")
	{
		kb.GET("/workspace", s.handleWorkspace)
		kb.GET("/bases", s.handleListBases)
		kb.POST("/bases", s.handleCreateBase)
		kb.PUT("/bases/:slug", s.handleUpdateBase)
		kb.DELETE("/bases/:slug", s.handleDeleteBase)
		kb.GET("/bases/:slug/tree", s.handleTree)
		kb.GET("/bases/:slug/doc", s.handleReadDoc)
		kb.PUT("/bases/:slug/doc", s.handleSaveDoc)
		kb.GET("/bases/:slug/suggestions", s.handleListSuggestions)
		kb.DELETE("/suggestions", s.handleDeleteSuggestion)
		kb.POST("/bases/:slug/dirs", s.handleCreateDir)
		kb.POST("/nodes/rename", s.handleRenameNode)
		kb.POST("/nodes/move", s.handleMoveNode)
		kb.DELETE("/bases/:slug/nodes", s.handleDeleteNode)
	}
}

func respondServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrInvalidSlug):
		httpx.RespondError(c, http.StatusBadRequest, "invalid_slug")
	case errors.Is(err, ErrInvalidName):
		httpx.RespondError(c, http.StatusBadRequest, "invalid_name")
	case errors.Is(err, ErrInvalidPath):
		httpx.RespondError(c, http.StatusBadRequest, "invalid_path")
	case errors.Is(err, ErrInvalidExt):
		httpx.RespondError(c, http.StatusBadRequest, "invalid_extension")
	case errors.Is(err, ErrPathEscaped):
		httpx.RespondError(c, http.StatusBadRequest, "path_escaped")
	case errors.Is(err, ErrInvalidTarget):
		httpx.RespondError(c, http.StatusBadRequest, "invalid_target")
	case errors.Is(err, ErrBaseNotFound):
		httpx.RespondError(c, http.StatusNotFound, "knowledge_base_not_found")
	case errors.Is(err, ErrNodeNotFound):
		httpx.RespondError(c, http.StatusNotFound, "node_not_found")
	case errors.Is(err, ErrBaseExists):
		httpx.RespondError(c, http.StatusConflict, "knowledge_base_exists")
	case errors.Is(err, ErrNodeExists):
		httpx.RespondError(c, http.StatusConflict, "node_exists")
	case errors.Is(err, ErrInboxProtected):
		httpx.RespondError(c, http.StatusForbidden, "inbox_protected")
	case errors.Is(err, ErrRootProtected):
		httpx.RespondError(c, http.StatusBadRequest, "root_protected")
	default:
		httpx.RespondError(c, http.StatusInternalServerError, "server_error")
	}
}

func (s *Service) handleWorkspace(c *gin.Context) {
	c.JSON(http.StatusOK, s.Workspace())
}

func (s *Service) handleListBases(c *gin.Context) {
	bases, err := s.ListBases()
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"bases": bases})
}

func (s *Service) handleCreateBase(c *gin.Context) {
	var req CreateBaseInput
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	base, err := s.CreateBase(req)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, base)
}

func (s *Service) handleUpdateBase(c *gin.Context) {
	var req UpdateBaseInput
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	base, err := s.UpdateBase(c.Param("slug"), req)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, base)
}

func (s *Service) handleDeleteBase(c *gin.Context) {
	if err := s.DeleteBase(c.Param("slug")); err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

func (s *Service) handleTree(c *gin.Context) {
	tree, err := s.Tree(c.Param("slug"))
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, tree)
}

func (s *Service) handleReadDoc(c *gin.Context) {
	doc, err := s.ReadDoc(c.Param("slug"), c.Query("path"))
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, doc)
}

func (s *Service) handleSaveDoc(c *gin.Context) {
	var req SaveDocInput
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	doc, err := s.SaveDoc(c.Param("slug"), req)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, doc)
}

func (s *Service) handleCreateDir(c *gin.Context) {
	var req CreateDirInput
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	node, err := s.CreateDir(c.Param("slug"), req.Path)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, node)
}

func (s *Service) handleRenameNode(c *gin.Context) {
	var req RenameNodeInput
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	res, err := s.RenameNode(req)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (s *Service) handleMoveNode(c *gin.Context) {
	var req MoveNodeInput
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	res, err := s.MoveNode(req)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (s *Service) handleDeleteNode(c *gin.Context) {
	if err := s.DeleteNode(c.Param("slug"), c.Query("path")); err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

func (s *Service) handleListSuggestions(c *gin.Context) {
	suggestions, err := s.ListSuggestions(c.Param("slug"), c.Query("path"))
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"suggestions": suggestions})
}

func (s *Service) handleDeleteSuggestion(c *gin.Context) {
	if err := s.DeleteSuggestion(c.Query("inboxPath")); err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}
