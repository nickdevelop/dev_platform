package terminal

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"devplatform/internal/core/platform"
	"devplatform/internal/transport/httpx"
)

func abortWithError(c *gin.Context, status int, code string) {
	httpx.RespondError(c, status, code)
}

// checkSameOrigin verifies that the WebSocket handshake Origin header (if present)
// matches the request Host, preventing Cross-Site WebSocket Hijacking (CSWSH).
func checkSameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		// Non-browser clients (e.g. testing tools, CLI) do not send Origin.
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

var upgrader = websocket.Upgrader{
	CheckOrigin:     checkSameOrigin,
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
}

// RegisterRoutes mounts terminal REST API endpoints on the given router group.
func (s *Service) RegisterRoutes(rg *gin.RouterGroup) {
	terminal := rg.Group("/terminal")
	{
		terminal.GET("/status", s.handleStatus)
		terminal.GET("/local/shells/scan", s.handleScanShells)
		terminal.GET("/local/shell", s.handleGetLocalShell)
		terminal.PUT("/local/shell", s.handleUpdateLocalShell)
		terminal.POST("/local/shell/reset", s.handleResetLocalShell)
		terminal.POST("/local/shell/validate", s.handleValidateLocalShell)
		terminal.GET("/config", s.handleGetConfig)
		terminal.PUT("/config", s.handleUpdateConfig)
		terminal.POST("/config/reset", s.handleResetConfig)
		terminal.GET("/servers", s.handleListServers)
		terminal.GET("/servers/:id", s.handleGetServer)
		terminal.POST("/servers", s.handleCreateServer)
		terminal.PUT("/servers/:id", s.handleUpdateServer)
		terminal.DELETE("/servers/:id", s.handleDeleteServer)
		terminal.POST("/servers/test", s.handleTestConnection)
		terminal.GET("/ws/:serverId", s.handleWebSocket)
	}
}

func (s *Service) handleStatus(c *gin.Context) {
	c.JSON(http.StatusOK, s.Status())
}

func (s *Service) handleScanShells(c *gin.Context) {
	shells := s.ScanShells()
	c.JSON(http.StatusOK, shells)
}

func (s *Service) handleGetLocalShell(c *gin.Context) {
	dto, err := s.GetEffectiveLocalShell(c.Request.Context())
	if err != nil {
		abortWithError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusOK, dto)
}

func (s *Service) handleUpdateLocalShell(c *gin.Context) {
	var req UpdateLocalShellRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abortWithError(c, http.StatusBadRequest, "invalid_body")
		return
	}
	dto, err := s.UpdateLocalShell(c.Request.Context(), req)
	if err != nil {
		httpx.RespondErrorWithMessage(c, http.StatusBadRequest, "invalid_shell_path", err.Error())
		return
	}
	c.JSON(http.StatusOK, dto)
}

func (s *Service) handleResetLocalShell(c *gin.Context) {
	dto, err := s.ResetLocalShell(c.Request.Context())
	if err != nil {
		abortWithError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusOK, dto)
}

func (s *Service) handleValidateLocalShell(c *gin.Context) {
	var req ValidateShellRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abortWithError(c, http.StatusBadRequest, "invalid_body")
		return
	}
	if err := s.ValidateShellPath(req.Path); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"ok": false, "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "message": "Shell 路径有效且可执行"})
}

func (s *Service) handleGetConfig(c *gin.Context) {
	cfg, err := s.GetTerminalConfig(c.Request.Context())
	if err != nil {
		abortWithError(c, http.StatusInternalServerError, "load_failed")
		return
	}
	c.JSON(http.StatusOK, cfg)
}

func (s *Service) handleUpdateConfig(c *gin.Context) {
	var req UpdateTerminalConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abortWithError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	cfg, err := s.UpdateTerminalConfig(c.Request.Context(), req)
	if err != nil {
		abortWithError(c, http.StatusInternalServerError, "save_failed")
		return
	}
	c.JSON(http.StatusOK, cfg)
}

func (s *Service) handleResetConfig(c *gin.Context) {
	cfg, err := s.ResetTerminalConfig(c.Request.Context())
	if err != nil {
		abortWithError(c, http.StatusInternalServerError, "reset_failed")
		return
	}
	c.JSON(http.StatusOK, cfg)
}

func (s *Service) handleListServers(c *gin.Context) {
	servers, err := s.ListServers(c.Request.Context())
	if err != nil {
		abortWithError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusOK, servers)
}

func (s *Service) handleGetServer(c *gin.Context) {
	idParam := c.Param("id")
	id, err := strconv.ParseUint(idParam, 10, 32)
	if err != nil {
		abortWithError(c, http.StatusBadRequest, "invalid_server_id")
		return
	}

	server, err := s.GetServer(c.Request.Context(), uint(id))
	if err != nil {
		if errors.Is(err, ErrServerNotFound) {
			abortWithError(c, http.StatusNotFound, "server_not_found")
			return
		}
		abortWithError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusOK, server)
}

func (s *Service) handleCreateServer(c *gin.Context) {
	var req CreateServerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abortWithError(c, http.StatusBadRequest, "invalid_body")
		return
	}

	created, err := s.CreateServer(c.Request.Context(), req)
	if err != nil {
		abortWithError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusCreated, created)
}

func (s *Service) handleUpdateServer(c *gin.Context) {
	idParam := c.Param("id")
	id, err := strconv.ParseUint(idParam, 10, 32)
	if err != nil {
		abortWithError(c, http.StatusBadRequest, "invalid_server_id")
		return
	}

	var req UpdateServerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abortWithError(c, http.StatusBadRequest, "invalid_body")
		return
	}

	updated, err := s.UpdateServer(c.Request.Context(), uint(id), req)
	if err != nil {
		if errors.Is(err, ErrLocalImmutable) {
			abortWithError(c, http.StatusForbidden, "local_server_immutable")
			return
		}
		if errors.Is(err, ErrServerNotFound) {
			abortWithError(c, http.StatusNotFound, "server_not_found")
			return
		}
		abortWithError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusOK, updated)
}

func (s *Service) handleDeleteServer(c *gin.Context) {
	idParam := c.Param("id")
	id, err := strconv.ParseUint(idParam, 10, 32)
	if err != nil {
		abortWithError(c, http.StatusBadRequest, "invalid_server_id")
		return
	}

	err = s.DeleteServer(c.Request.Context(), uint(id))
	if err != nil {
		if errors.Is(err, ErrLocalImmutable) {
			abortWithError(c, http.StatusForbidden, "local_server_immutable")
			return
		}
		if errors.Is(err, ErrServerNotFound) {
			abortWithError(c, http.StatusNotFound, "server_not_found")
			return
		}
		abortWithError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Service) handleTestConnection(c *gin.Context) {
	var req TestConnectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abortWithError(c, http.StatusBadRequest, "invalid_body")
		return
	}

	if err := s.TestConnection(c.Request.Context(), req); err != nil {
		abortWithError(c, http.StatusBadRequest, "connection_failed")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "message": "连接测试成功"})
}

func (s *Service) handleWebSocket(c *gin.Context) {
	idParam := c.Param("serverId")
	serverID, err := strconv.ParseUint(idParam, 10, 32)
	if err != nil {
		abortWithError(c, http.StatusBadRequest, "invalid_server_id")
		return
	}

	// Read initial cols and rows from query params
	cols := uint16(80)
	rows := uint16(24)
	if qCols := c.Query("cols"); qCols != "" {
		if v, err := strconv.ParseUint(qCols, 10, 16); err == nil && v > 0 {
			cols = uint16(v)
		}
	}
	if qRows := c.Query("rows"); qRows != "" {
		if v, err := strconv.ParseUint(qRows, 10, 16); err == nil && v > 0 {
			rows = uint16(v)
		}
	}

	if serverID == 0 && !s.platform.PTY().Supported() {
		abortWithError(c, http.StatusNotImplemented, "terminal_unsupported")
		return
	}

	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("terminal ws upgrade failed: %v", err)
		return
	}
	defer conn.Close()

	cwd := strings.TrimSpace(c.Query("cwd"))
	session, err := s.Connect(c.Request.Context(), uint(serverID), rows, cols, cwd)
	if err != nil {
		log.Printf("terminal: connect server %d failed: %v", serverID, err)
		if errors.Is(err, platform.ErrUnsupported) {
			_ = conn.WriteMessage(websocket.TextMessage, []byte("\r\n\x1b[31m[错误] 宿主平台不支持本地终端（仅限 Linux）\x1b[0m\r\n"))
		} else {
			_ = conn.WriteMessage(websocket.TextMessage, []byte("\r\n\x1b[31m[连接失败] 无法建立终端会话，请检查服务器配置或服务端日志\x1b[0m\r\n"))
		}
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseInternalServerErr, "connection_failed"),
			time.Now().Add(time.Second))
		return
	}
	defer func() {
		_ = s.CloseSession(session.ID())
	}()

	var closeOnce sync.Once
	closeBoth := func() {
		closeOnce.Do(func() {
			_ = session.Close()
			_ = conn.Close()
		})
	}

	// Goroutine 1: Session -> WebSocket
	go func() {
		defer closeBoth()
		buf := make([]byte, 4096)
		for {
			n, err := session.Read(buf)
			if n > 0 {
				if werr := conn.WriteMessage(websocket.BinaryMessage, buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				if !errors.Is(err, io.EOF) {
					_ = conn.WriteMessage(websocket.TextMessage, []byte("\r\n\x1b[33m[会话已断开]\x1b[0m\r\n"))
				}
				return
			}
		}
	}()

	// Pump incoming from WebSocket -> Session
	for {
		msgType, msg, err := conn.ReadMessage()
		if err != nil {
			break
		}

		switch msgType {
		case websocket.BinaryMessage:
			if _, err := session.Write(msg); err != nil {
				return
			}
		case websocket.TextMessage:
			// May be control JSON or plain input
			var ctrl WSClientMessage
			if err := json.Unmarshal(msg, &ctrl); err == nil && ctrl.Type != "" {
				switch ctrl.Type {
				case "resize":
					if ctrl.Cols > 0 && ctrl.Rows > 0 {
						_ = session.Resize(ctrl.Rows, ctrl.Cols)
					}
				case "input":
					if ctrl.Data != "" {
						_, _ = session.Write([]byte(ctrl.Data))
					}
				}
			} else {
				// Raw string input
				_, _ = session.Write(msg)
			}
		}
	}
	closeBoth()
}
