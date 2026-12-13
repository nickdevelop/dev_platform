package settings

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
)

func (s *Service) handleListCoderPlugins(c *gin.Context) {
	list, err := s.CoderPlugins()
	if err != nil {
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.JSON(http.StatusOK, gin.H{"plugins": list})
}

func (s *Service) handleCreateCoderPlugin(c *gin.Context) {
	var req CoderPlugin
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	created, err := s.CreateCoderPlugin(req)
	if err != nil {
		if errors.Is(err, ErrInvalidCoderPlugin) {
			respondError(c, http.StatusBadRequest, "invalid_plugin")
			return
		}
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.JSON(http.StatusCreated, created)
}

func (s *Service) handleUpdateCoderPlugin(c *gin.Context) {
	var req CoderPlugin
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	updated, err := s.UpdateCoderPlugin(c.Param("pluginId"), req)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidCoderPlugin):
			respondError(c, http.StatusBadRequest, "invalid_plugin")
		case errors.Is(err, ErrCoderPluginNotFound):
			respondError(c, http.StatusNotFound, "not_found")
		default:
			respondError(c, http.StatusInternalServerError, "server_error")
		}
		return
	}
	c.JSON(http.StatusOK, updated)
}

func (s *Service) handleDeleteCoderPlugin(c *gin.Context) {
	if err := s.DeleteCoderPlugin(c.Param("pluginId")); err != nil {
		if errors.Is(err, ErrCoderPluginNotFound) {
			respondError(c, http.StatusNotFound, "not_found")
			return
		}
		respondError(c, http.StatusInternalServerError, "server_error")
		return
	}
	c.Status(http.StatusNoContent)
}
