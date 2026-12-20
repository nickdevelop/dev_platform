// Package http wires the platform's HTTP API.
package http

import (
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"devplatform/internal/app/agentdata"
	"devplatform/internal/app/agentmodels"
	"devplatform/internal/app/agentusage"
	"devplatform/internal/app/auth"
	"devplatform/internal/app/bot"
	"devplatform/internal/app/chat"
	"devplatform/internal/app/events"
	"devplatform/internal/app/groups"
	"devplatform/internal/app/instances"
	"devplatform/internal/app/knowledge"
	"devplatform/internal/app/mcp"
	"devplatform/internal/app/memory"
	"devplatform/internal/app/modelconfig"
	"devplatform/internal/app/projects"
	"devplatform/internal/app/prompts"
	"devplatform/internal/app/proxy"
	"devplatform/internal/app/roles"
	"devplatform/internal/app/sessions"
	"devplatform/internal/app/settings"
	"devplatform/internal/app/tasks"
	"devplatform/internal/app/terminal"
)

// maxRequestBodyBytes bounds every API request body (1 MiB). All platform
// request DTOs are tiny JSON objects; a larger body is malformed or hostile
// and is rejected before it can be buffered.
const maxRequestBodyBytes = 1 << 20

// maxImageRequestBodyBytes bounds the routes whose user turn may carry
// images: pure chat and agent sessions. A message may carry up to four 5 MiB
// images, which base64 expands to roughly 27 MiB; 32 MiB leaves room for JSON
// framing without weakening the limit of every other API route.
const maxImageRequestBodyBytes = 32 << 20

// maxFileUploadRequestBodyBytes bounds multipart project file uploads (1 GiB).
// Workspace uploads may carry archives, compiled binaries or large datasets,
// while staying bounded to prevent host disk exhaustion.
const maxFileUploadRequestBodyBytes = 1024 << 20

// limitRequestBody caps the request body a handler may read from. Reads past
// the cap fail, so gin's binder reports the malformed request instead of the
// server buffering an unbounded payload.
func limitRequestBody(max int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, max)
		}
		c.Next()
	}
}

// Dependencies carries the collaborators the API routes need. Later tasks
// extend this struct (database, workspace services); services are injected
// explicitly so the router owns no global state.
type Dependencies struct {
	// Auth provides password login, sessions and CSRF. When nil, only the
	// public health route is served (used by tests that do not need auth).
	Auth *auth.Service
	// Projects manages project records and their directories. When set
	// together with Auth, the project routes are served under /api/projects
	// behind RequireSession; it requires Auth to be set.
	Projects *projects.Service
	// Settings manages platform-wide appearance and agent configuration. When
	// set together with Auth, the settings routes are served under
	// /api/settings behind RequireSession.
	Settings *settings.Service
	// Models manages OpenAI-compatible model services and their models. When
	// set together with Auth, the model routes are served under
	// /api/model-services and /api/models behind RequireSession.
	Models *modelconfig.Service
	// Instances manages per-project agent instances and their event fan-out.
	// When set together with Auth, the instance routes are served under
	// /api/projects/{id}/instances behind RequireSession.
	Instances *instances.Service
	// AgentModels owns the platform-wide, persisted model catalogs of agent
	// backends. When set together with Auth, the model routes are served under
	// /api/agent-backends/{backend}/models behind RequireSession.
	AgentModels *agentmodels.Service
	// AgentUsage queries quota and usage information from agent backends.
	// When set together with Auth, the usage routes are served under
	// /api/agent-backends/{backend}/usage behind RequireSession.
	AgentUsage *agentusage.Service
	// Sessions manages the platform session index, native-session discovery
	// and the normalized SSE stream. When set together with Auth, the session
	// routes are served under /api/projects/{id}/sessions behind
	// RequireSession.
	Sessions *sessions.Service
	// Tasks manages tasks, flows, orchestration, and scheduling.
	Tasks *tasks.Service
	// Groups manages team groups, member roles, and group tasks.
	Groups *groups.Service
	// Prompts manages reusable prompt templates.
	Prompts *prompts.Service
	// Roles manages reusable agent roles.
	Roles *roles.Service
	// Terminal manages server connections and interactive terminal sessions.
	Terminal *terminal.Service
	// Chats manages global, non-agent conversations that call an
	// OpenAI-compatible model service directly. When set together with Auth,
	// the chat routes are served under /api/chats behind RequireSession and
	// carry the larger image-message body limit.
	Chats *chat.Service
	// Events manages platform-wide multiplexed real-time SSE event bus streaming.
	Events *events.Service
	// Proxy manages contextpath exposure for local directories and ports.
	Proxy *proxy.Service
	// AgentData manages the transcript data of the backends that persist
	// their sessions in the platform database (the embedded agent). The
	// settings center lists and deletes those sessions through it.
	AgentData *agentdata.Service
	// Bot manages external IM bot channels and channel-bound conversations.
	Bot *bot.Service
	// Memory manages long-term agent memories and recall/extraction policies.
	Memory *memory.Service
	// MCP manages external MCP integrations, unified tool aggregation and gateway.
	MCP *mcp.Service
	// Knowledge manages Markdown knowledge bases and the hidden organizer workspace.
	Knowledge *knowledge.Service
	// WebDir is the directory holding the built web UI assets (the Vite
	// build output, typically web/dist). When non-empty, the engine serves
	// the single-page app from it so the UI and the API share one origin in
	// production: /api routes always take precedence, and unknown non-API
	// paths fall back to the SPA entry. Empty disables static hosting.
	WebDir string
}

// NewRouter builds the Gin engine with all API routes registered.
func NewRouter(deps Dependencies) *gin.Engine {
	router := gin.New()
	// AccessLog runs before Recovery so even a panicking handler still
	// produces one access line (with its 500 status) carrying the response
	// time needed to spot stuck operations. Compress sits between them: it
	// must wrap the handlers (including Recovery's error write) but stay
	// inside AccessLog, which reads the final status after the wrapper has
	// flushed.
	router.Use(AccessLog(), Compress(), gin.Recovery())

	// The platform is exposed directly on the LAN with no reverse proxy in
	// front of it, so no proxy headers (X-Forwarded-*) are trusted when the
	// engine derives a client address; a client cannot forge them.
	_ = router.SetTrustedProxies(nil)

	router.GET("/api/health", handleHealth)

	if deps.Auth != nil {
		// Enforce CSRF on every mutating /api request centrally so no
		// management route can accidentally omit it, while leaving public
		// data-plane routes (/proxy/*) free to forward arbitrary HTTP methods.
		api := router.Group("/api", auth.RequireCSRF())

		// Auth routes keep the standard body limit but are not session
		// protected (login itself must be reachable without a session).
		authRoutes := api.Group("", limitRequestBody(maxRequestBodyBytes))
		deps.Auth.RegisterRoutes(authRoutes)

		// Management routes share one session-protected group so no route
		// can accidentally omit authentication (CSRF is installed globally
		// above).
		authenticated := api.Group("", auth.RequireSession(deps.Auth))
		protected := authenticated.Group("", limitRequestBody(maxRequestBodyBytes))
		if deps.Projects != nil {
			uploadGroup := authenticated.Group("", limitRequestBody(maxFileUploadRequestBodyBytes))
			deps.Projects.RegisterRoutes(protected, uploadGroup)
			deps.Projects.RegisterPreviewRoutes(api)
		}
		if deps.Settings != nil {
			deps.Settings.RegisterRoutes(protected)
		}
		if deps.AgentData != nil {
			deps.AgentData.RegisterRoutes(protected)
		}
		if deps.Models != nil {
			deps.Models.RegisterRoutes(protected)
		}
		if deps.Instances != nil {
			deps.Instances.RegisterRoutes(protected)
		}
		if deps.AgentModels != nil {
			deps.AgentModels.RegisterRoutes(protected)
		}
		if deps.AgentUsage != nil {
			deps.AgentUsage.RegisterRoutes(protected)
		}
		if deps.Sessions != nil {
			// Session create/send turns may carry the same attached images as
			// pure chat, so this group gets the larger cap too. It is still
			// inside RequireSession and the global CSRF middleware.
			sessions := authenticated.Group("", limitRequestBody(maxImageRequestBodyBytes))
			deps.Sessions.RegisterRoutes(sessions)
			deps.Sessions.RegisterInteractionRoutes(sessions)
		}
		if deps.Tasks != nil {
			deps.Tasks.RegisterRoutes(protected)
		}
		if deps.Groups != nil {
			deps.Groups.RegisterRoutes(protected)
		}
		if deps.Prompts != nil {
			deps.Prompts.RegisterRoutes(protected)
		}
		if deps.Roles != nil {
			deps.Roles.RegisterRoutes(protected)
		}
		if deps.Terminal != nil {
			deps.Terminal.RegisterRoutes(protected)
		}
		if deps.Proxy != nil {
			deps.Proxy.RegisterRoutes(protected)
		}
		if deps.Chats != nil {
			// Chat messages may carry images; only this group gets the larger
			// cap. It is still inside RequireSession and the global CSRF
			// middleware.
			chats := authenticated.Group("", limitRequestBody(maxImageRequestBodyBytes))
			deps.Chats.RegisterRoutes(chats)
		}
		if deps.Events != nil {
			deps.Events.RegisterRoutes(authenticated)
		}
		if deps.Bot != nil {
			deps.Bot.RegisterRoutes(protected)
		}
		if deps.Memory != nil {
			deps.Memory.RegisterRoutes(protected)
		}
		if deps.MCP != nil {
			deps.MCP.RegisterRoutes(protected)
		}
		if deps.Knowledge != nil {
			deps.Knowledge.RegisterRoutes(protected)
		}
	}

	if deps.Proxy != nil {
		proxy.RegisterGateway(router, deps.Proxy)
	}

	if deps.WebDir != "" {
		serveStatic(router, deps.WebDir)
	}

	return router
}

// mcpStatusWriter records the HTTP status code written by the MCP gateway handler
// while preserving Flusher and ResponseController Unwrap compatibility for SSE.
type mcpStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *mcpStatusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *mcpStatusWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *mcpStatusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func wrapMCPGateway(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &mcpStatusWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("mcp gateway panic: %v", rec)
				if sw.status == http.StatusOK {
					sw.Header().Set("Content-Type", "application/json")
					sw.WriteHeader(http.StatusInternalServerError)
					_, _ = sw.Write([]byte(`{"error":"internal_error"}`))
				}
			}
			log.Printf("http %s %s -> %d (%s)", r.Method, r.URL.Path, sw.status, time.Since(start).Round(time.Millisecond))
		}()
		next.ServeHTTP(sw, r)
	})
}

// NewHTTPHandler builds the top-level HTTP handler combining the CSRF-protected
// Gin management router with the Bearer-Token-authenticated unified MCP gateway
// mounted at /mcp (wrapped with access logging and panic recovery).
func NewHTTPHandler(deps Dependencies) http.Handler {
	router := NewRouter(deps)
	if deps.MCP == nil {
		return router
	}
	mcpHandler := wrapMCPGateway(deps.MCP.GatewayHandler())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/mcp/") {
			mcpHandler.ServeHTTP(w, r)
			return
		}
		router.ServeHTTP(w, r)
	})
}
