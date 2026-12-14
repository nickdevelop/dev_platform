package settings

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"devplatform/internal/transport/httpx"
)

// RegisterRoutes registers the settings routes under r. The caller must
// protect r with session authentication (auth.RequireSession); CSRF
// enforcement is installed globally by the platform router.
func (s *Service) RegisterRoutes(r gin.IRouter) {
	r.GET("/settings/appearance", s.handleGetAppearance)
	r.PUT("/settings/appearance", s.handlePutAppearance)
	r.GET("/settings/quick-assistant", s.handleGetQuickAssistant)
	r.PUT("/settings/quick-assistant", s.handlePutQuickAssistant)
	r.GET("/settings/prompt-polish", s.handleGetPromptPolish)
	r.PUT("/settings/prompt-polish", s.handlePutPromptPolish)
	r.GET("/settings/agent-general", s.handleGetAgentGeneral)
	r.PUT("/settings/agent-general", s.handlePutAgentGeneral)
	r.GET("/settings/engines", s.handleGetEngines)
	r.PUT("/settings/engines", s.handlePutEngines)
	r.GET("/settings/engines/coder/plugins", s.handleListCoderPlugins)
	r.POST("/settings/engines/coder/plugins", s.handleCreateCoderPlugin)
	r.PUT("/settings/engines/coder/plugins/:pluginId", s.handleUpdateCoderPlugin)
	r.DELETE("/settings/engines/coder/plugins/:pluginId", s.handleDeleteCoderPlugin)
	r.GET("/agents", s.handleListAgents)
	r.PUT("/agents/:backend", s.handleSetAgentEnabled)
	r.PUT("/agents/:backend/path", s.handleSetAgentPath)
	r.PUT("/agents/:backend/mode", s.handleSetAgentMode)
	r.PUT("/agents/:backend/permission-mode", s.handleSetAgentPermissionMode)
	r.PUT("/agents/:backend/history-mode", s.handleSetAgentHistoryMode)
	r.PUT("/agents/:backend/subagent-models", s.handleSetAgentSubagentModels)
	r.PUT("/agents/:backend/idle-timeout", s.handleSetAgentIdleTimeout)
	r.POST("/agents/:backend/detect", s.handleDetectAgent)
}

// respondError stops the chain and writes a JSON error envelope.
func respondError(c *gin.Context, status int, code string) {
	httpx.RespondError(c, status, code)
}

func (s *Service) handleGetAppearance(c *gin.Context) {
	appearance, err := s.Appearance()
	if err != nil {
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.JSON(http.StatusOK, appearance)
}

func (s *Service) handlePutAppearance(c *gin.Context) {
	var request Appearance
	if err := c.ShouldBindJSON(&request); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	saved, err := s.SetAppearance(request)
	if err != nil {
		if errors.Is(err, ErrInvalidAppearance) {
			respondError(c, http.StatusBadRequest, "invalid_appearance")
			return
		}
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.JSON(http.StatusOK, saved)
}

func (s *Service) handleGetQuickAssistant(c *gin.Context) {
	config, err := s.QuickAssistant()
	if err != nil {
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.JSON(http.StatusOK, config)
}

func (s *Service) handlePutQuickAssistant(c *gin.Context) {
	var request QuickAssistant
	if err := c.ShouldBindJSON(&request); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	saved, err := s.SetQuickAssistant(request)
	if err != nil {
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.JSON(http.StatusOK, saved)
}

func (s *Service) handleGetPromptPolish(c *gin.Context) {
	config, err := s.PromptPolish()
	if err != nil {
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.JSON(http.StatusOK, config)
}

func (s *Service) handlePutPromptPolish(c *gin.Context) {
	var request PromptPolish
	if err := c.ShouldBindJSON(&request); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	saved, err := s.SetPromptPolish(request)
	if err != nil {
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.JSON(http.StatusOK, saved)
}

// jsonMarshal and jsonUnmarshal are tiny indirections so the service has one
// place to change if the encoding ever does.
func jsonMarshal(value any) (string, error) {
	data, err := json.Marshal(value)
	return string(data), err
}

func jsonUnmarshal(data string, target any) error {
	return json.Unmarshal([]byte(data), target)
}
