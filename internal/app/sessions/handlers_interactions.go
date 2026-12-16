package sessions

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// RegisterInteractionRoutes registers the capability-gated interaction routes:
// tool approval and question forms. Sending messages and interrupting a turn
// are generic and live in RegisterRoutes.
func (s *Service) RegisterInteractionRoutes(r gin.IRouter) {
	r.GET("/projects/:id/sessions/:sessionId/permission", s.handlePermissionList)
	r.POST("/projects/:id/sessions/:sessionId/permission/:requestId/reply", s.handlePermissionReply)
	r.GET("/projects/:id/sessions/:sessionId/form", s.handleFormList)
	r.POST("/projects/:id/sessions/:sessionId/form/:formId/reply", s.handleFormReply)
}

type permissionListResponse struct {
	Permissions []PermissionRequest `json:"permissions"`
}

type permissionReplyRequest struct {
	Decision string `json:"decision"`
	Message  string `json:"message"`
}

type formListResponse struct {
	Forms []FormInfo `json:"forms"`
}

type formReplyRequest struct {
	Answer map[string]any `json:"answer"`
	Action string         `json:"action,omitempty"`
}

func (s *Service) handlePermissionList(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	sessionID := c.Param("sessionId")
	if sessionID == "" {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	list, err := s.ListPermissionRequests(c.Request.Context(), id, sessionID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, permissionListResponse{Permissions: list})
}

func (s *Service) handlePermissionReply(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	sessionID := c.Param("sessionId")
	requestID := c.Param("requestId")
	if sessionID == "" || requestID == "" {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	var req permissionReplyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	if err := s.ReplyPermissionRequest(c.Request.Context(), id, sessionID, requestID, req.Decision, req.Message); err != nil {
		respondServiceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Service) handleFormList(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	sessionID := c.Param("sessionId")
	if sessionID == "" {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	list, err := s.ListForms(c.Request.Context(), id, sessionID)
	if err != nil {
		respondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, formListResponse{Forms: list})
}

func (s *Service) handleFormReply(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	sessionID := c.Param("sessionId")
	formID := c.Param("formId")
	if sessionID == "" || formID == "" {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	var req formReplyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	if err := s.ReplyForm(c.Request.Context(), id, sessionID, formID, req.Answer, req.Action); err != nil {
		respondServiceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
