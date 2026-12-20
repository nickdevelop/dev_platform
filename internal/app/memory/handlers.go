package memory

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"devplatform/internal/transport/httpx"
)

// RegisterRoutes mounts memory management and policy endpoints under /api.
func (s *Service) RegisterRoutes(group *gin.RouterGroup) {
	memories := group.Group("/memories")
	memories.GET("", s.handleList)
	memories.POST("", s.handleCreate)
	memories.POST("/search", s.handleSearch)
	memories.POST("/reindex", s.handleReindex)
	memories.GET("/:id", s.handleGet)
	memories.PUT("/:id", s.handleUpdate)
	memories.DELETE("/:id", s.handleDelete)

	group.GET("/settings/memory", s.handleGetPolicy)
	group.PUT("/settings/memory", s.handleUpdatePolicy)
}

func (s *Service) handleList(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))
	var projectID uint
	if raw := c.Query("projectId"); raw != "" {
		if v, err := strconv.ParseUint(raw, 10, 64); err == nil {
			projectID = uint(v)
		}
	}
	items, total, err := s.List(ListQuery{
		Scope:     c.Query("scope"),
		ProjectID: projectID,
		Category:  c.Query("category"),
		Keyword:   c.Query("keyword"),
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		log.Printf("memory: list failed: %v", err)
		httpx.RespondError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusOK, gin.H{"memories": items, "total": total})
}

func (s *Service) handleGet(c *gin.Context) {
	id, ok := httpx.ParseUintParam(c, "id", "invalid_id")
	if !ok {
		return
	}
	item, err := s.Get(id)
	if err != nil {
		respondMemoryError(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (s *Service) handleCreate(c *gin.Context) {
	var req CreateInput
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	if req.Source == "" {
		req.Source = SourceManual
	}
	item, err := s.Create(c.Request.Context(), req)
	if err != nil {
		respondMemoryError(c, err)
		return
	}
	c.JSON(http.StatusCreated, item)
}

func (s *Service) handleUpdate(c *gin.Context) {
	id, ok := httpx.ParseUintParam(c, "id", "invalid_id")
	if !ok {
		return
	}
	var req struct {
		Scope      *string  `json:"scope"`
		ProjectID  *uint    `json:"projectId"`
		Category   *string  `json:"category"`
		Title      *string  `json:"title"`
		Content    *string  `json:"content"`
		Tags       []string `json:"tags"`
		Importance *int     `json:"importance"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	item, err := s.Update(c.Request.Context(), id, UpdateInput{
		Scope:      req.Scope,
		ProjectID:  req.ProjectID,
		Category:   req.Category,
		Title:      req.Title,
		Content:    req.Content,
		Tags:       req.Tags,
		HasTags:    req.Tags != nil,
		Importance: req.Importance,
	})
	if err != nil {
		respondMemoryError(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (s *Service) handleDelete(c *gin.Context) {
	id, ok := httpx.ParseUintParam(c, "id", "invalid_id")
	if !ok {
		return
	}
	if err := s.Delete(id); err != nil {
		respondMemoryError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

func (s *Service) handleSearch(c *gin.Context) {
	var req SearchQuery
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	results, err := s.Search(c.Request.Context(), req)
	if err != nil {
		respondMemoryError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"results": results})
}

func (s *Service) handleReindex(c *gin.Context) {
	res, err := s.ReindexEmbeddings(c.Request.Context())
	if err != nil {
		respondMemoryError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (s *Service) handleGetPolicy(c *gin.Context) {
	cfg, err := s.GetPolicy()
	if err != nil {
		log.Printf("memory: get policy failed: %v", err)
		httpx.RespondError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusOK, cfg)
}

func (s *Service) handleUpdatePolicy(c *gin.Context) {
	var req PolicyConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	cfg, err := s.UpdatePolicy(req)
	if err != nil {
		respondMemoryError(c, err)
		return
	}
	c.JSON(http.StatusOK, cfg)
}

func respondMemoryError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrMemoryNotFound):
		httpx.RespondErrorWithMessage(c, http.StatusNotFound, "memory_not_found", err.Error())
	case errors.Is(err, ErrInvalidMemory), errors.Is(err, ErrInvalidPolicy):
		httpx.RespondErrorWithMessage(c, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		log.Printf("memory: internal error: %v", err)
		httpx.RespondError(c, http.StatusInternalServerError, "internal_error")
	}
}
