package mcp

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"devplatform/internal/core/agents"
	"devplatform/internal/transport/httpx"
)

// RegisterRoutes mounts the MCP management endpoints under /api.
func (s *Service) RegisterRoutes(group *gin.RouterGroup) {
	mcpGroup := group.Group("/mcp")
	mcpGroup.GET("/overview", s.handleOverview)
	mcpGroup.PUT("/gateway/settings", s.handleUpdateGatewaySettings)
	mcpGroup.POST("/gateway/token", s.handleRevealToken)
	mcpGroup.POST("/gateway/rotate-token", s.handleRotateToken)
	mcpGroup.POST("/agents/:backend/sync", s.handleSyncAgent)
	mcpGroup.DELETE("/agents/:backend/sync", s.handleUnsyncAgent)
	mcpGroup.GET("/servers", s.handleListServers)
	mcpGroup.POST("/servers", s.handleCreateServer)
	mcpGroup.POST("/servers/test", s.handleTestServer)
	mcpGroup.PUT("/servers/:id", s.handleUpdateServer)
	mcpGroup.DELETE("/servers/:id", s.handleDeleteServer)
	mcpGroup.POST("/servers/:id/reconnect", s.handleReconnectServer)
	mcpGroup.PUT("/server-tools/:slug", s.handleUpdateToolConfig)
}

func (s *Service) handleOverview(c *gin.Context) {
	dto, err := s.Overview(c.Request.Context())
	if err != nil {
		log.Printf("mcp: overview failed: %v", err)
		httpx.RespondError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusOK, dto)
}

func (s *Service) handleUpdateGatewaySettings(c *gin.Context) {
	var req struct {
		Enabled        bool `json:"enabled"`
		AutoSyncAgents bool `json:"autoSyncAgents"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	cfg, err := s.UpdateGatewaySettings(c.Request.Context(), req.Enabled, req.AutoSyncAgents)
	if err != nil {
		log.Printf("mcp: update gateway settings failed: %v", err)
		httpx.RespondError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusOK, cfg)
}

func (s *Service) handleRevealToken(c *gin.Context) {
	token, err := s.EnsureGatewayToken(c.Request.Context())
	if err != nil {
		log.Printf("mcp: reveal gateway token failed: %v", err)
		httpx.RespondError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token})
}

func (s *Service) handleRotateToken(c *gin.Context) {
	token, err := s.RotateGatewayToken(c.Request.Context())
	if err != nil {
		log.Printf("mcp: rotate gateway token failed: %v", err)
		httpx.RespondError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token, "tokenMasked": maskToken(token)})
}

func (s *Service) handleSyncAgent(c *gin.Context) {
	backend := agents.BackendID(strings.TrimSpace(c.Param("backend")))
	if !backend.Valid() {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_backend")
		return
	}
	item, err := s.SyncAgent(c.Request.Context(), backend)
	if err != nil {
		respondMCPError(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (s *Service) handleUnsyncAgent(c *gin.Context) {
	backend := agents.BackendID(strings.TrimSpace(c.Param("backend")))
	if !backend.Valid() {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_backend")
		return
	}
	item, err := s.UnsyncAgent(c.Request.Context(), backend)
	if err != nil {
		respondMCPError(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (s *Service) handleListServers(c *gin.Context) {
	servers, err := s.ListServers(c.Request.Context())
	if err != nil {
		log.Printf("mcp: list servers failed: %v", err)
		httpx.RespondError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusOK, gin.H{"servers": servers})
}

func (s *Service) handleCreateServer(c *gin.Context) {
	var req ServerInput
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	item, err := s.CreateServer(c.Request.Context(), req)
	if err != nil {
		respondMCPError(c, err)
		return
	}
	c.JSON(http.StatusCreated, item)
}

func (s *Service) handleUpdateServer(c *gin.Context) {
	id, ok := httpx.ParseUintParam(c, "id", "invalid_id")
	if !ok {
		return
	}
	var req ServerInput
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	item, err := s.UpdateServer(c.Request.Context(), id, req)
	if err != nil {
		respondMCPError(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (s *Service) handleDeleteServer(c *gin.Context) {
	id, ok := httpx.ParseUintParam(c, "id", "invalid_id")
	if !ok {
		return
	}
	if err := s.DeleteServer(c.Request.Context(), id); err != nil {
		respondMCPError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

func (s *Service) handleTestServer(c *gin.Context) {
	var req ServerInput
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	tools, err := s.TestServer(c.Request.Context(), req)
	if err != nil {
		log.Printf("mcp: test server failed: %v", err)
		httpx.RespondErrorWithMessage(c, http.StatusBadGateway, "mcp_connect_failed", err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "tools": tools})
}

func (s *Service) handleReconnectServer(c *gin.Context) {
	id, ok := httpx.ParseUintParam(c, "id", "invalid_id")
	if !ok {
		return
	}
	item, err := s.ReconnectServer(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, ErrServerNotFound) {
			respondMCPError(c, err)
			return
		}
		c.JSON(http.StatusOK, item)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (s *Service) handleUpdateToolConfig(c *gin.Context) {
	slug := strings.TrimSpace(c.Param("slug"))
	if slug == "" {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_slug")
		return
	}
	var req ToolConfigInput
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.RespondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	item, err := s.UpdateToolConfig(c.Request.Context(), slug, req)
	if err != nil {
		respondMCPError(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func respondMCPError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrServerNotFound):
		httpx.RespondErrorWithMessage(c, http.StatusNotFound, "mcp_server_not_found", err.Error())
	case errors.Is(err, ErrServerConflict):
		httpx.RespondErrorWithMessage(c, http.StatusConflict, "mcp_server_conflict", err.Error())
	case errors.Is(err, ErrToolConflict):
		httpx.RespondErrorWithMessage(c, http.StatusConflict, "mcp_tool_conflict", err.Error())
	case errors.Is(err, ErrInvalidServer):
		httpx.RespondErrorWithMessage(c, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, ErrInvalidTool):
		httpx.RespondErrorWithMessage(c, http.StatusBadRequest, "invalid_tool_config", err.Error())
	case errors.Is(err, ErrToolNotFound):
		httpx.RespondErrorWithMessage(c, http.StatusNotFound, "mcp_tool_not_found", err.Error())
	case errors.Is(err, ErrUnsupported):
		httpx.RespondErrorWithMessage(c, http.StatusBadRequest, "unsupported_capability", err.Error())
	default:
		log.Printf("mcp: internal error: %v", err)
		httpx.RespondError(c, http.StatusInternalServerError, "internal_error")
	}
}
