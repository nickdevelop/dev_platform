package proxy

import (
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"devplatform/internal/app/auth"
	"devplatform/internal/transport/httpx"
)

// RegisterGateway mounts the transparent proxy gateway onto the Gin engine.
// It uses a single wildcard route /proxy/*any so all subpaths and methods are captured.
// It is public and completely unauthenticated, allowing direct demo sharing.
func RegisterGateway(router *gin.Engine, service *Service) {
	router.Any("/proxy/*any", createGatewayHandler(service))
}

func createGatewayHandler(service *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := strings.TrimPrefix(c.Param("any"), "/")
		if raw == "" {
			httpx.RespondError(c, http.StatusNotFound, "proxy_alias_required")
			return
		}

		parts := strings.SplitN(raw, "/", 2)
		alias := strings.ToLower(parts[0])

		// If accessed without trailing slash (e.g. /proxy/demo), redirect to /proxy/demo/
		// so relative links in HTML/JS resolve correctly.
		if len(parts) == 1 && !strings.HasSuffix(c.Request.URL.Path, "/") {
			target := "/proxy/" + alias + "/"
			if c.Request.URL.RawQuery != "" {
				target += "?" + c.Request.URL.RawQuery
			}
			c.Redirect(http.StatusMovedPermanently, target)
			return
		}

		p, err := service.GetByAlias(alias)
		if err != nil || !p.Enabled {
			httpx.RespondError(c, http.StatusNotFound, "proxy_not_found_or_disabled")
			return
		}

		subpath := "/"
		if len(parts) == 2 {
			subpath = "/" + parts[1]
		}

		switch p.Type {
		case TypeDirectory:
			serveDirectory(c, p)
		case TypePort:
			servePort(c, p, subpath)
		default:
			httpx.RespondError(c, http.StatusInternalServerError, "unsupported_proxy_type")
		}
	}
}

// safeStaticFS wraps http.Dir to prevent unauthenticated directory proxies
// from serving hidden dotfiles (.git, .env, etc.) or escaping via symlinks.
type safeStaticFS struct {
	root string
	fs   http.FileSystem
}

func newSafeStaticFS(dir string) http.FileSystem {
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		canonical = filepath.Clean(dir)
	}
	return &safeStaticFS{root: canonical, fs: http.Dir(dir)}
}

func (s *safeStaticFS) Open(name string) (http.File, error) {
	cleaned := path.Clean("/" + name)
	for _, seg := range strings.Split(strings.TrimPrefix(cleaned, "/"), "/") {
		if seg == "" {
			continue
		}
		if strings.HasPrefix(seg, ".") && seg != ".well-known" {
			return nil, os.ErrPermission
		}
	}
	candidate := filepath.Join(s.root, filepath.FromSlash(strings.TrimPrefix(cleaned, "/")))
	if canonical, err := filepath.EvalSymlinks(candidate); err == nil {
		rel, relErr := filepath.Rel(s.root, canonical)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, os.ErrPermission
		}
	}
	return s.fs.Open(name)
}

func serveDirectory(c *gin.Context, p ServiceProxy) {
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{})
	prefix := "/proxy/" + p.Alias
	fs := http.StripPrefix(prefix, http.FileServer(newSafeStaticFS(p.Target)))
	fs.ServeHTTP(c.Writer, c.Request)
}

// stripPlatformHeaders removes platform authentication cookies and CSRF headers
// before forwarding to local proxied services so same-origin demo targets
// cannot read platform session credentials, while preserving any non-platform cookies.
func stripPlatformHeaders(h http.Header) {
	if h == nil {
		return
	}
	h.Del("X-CSRF-Token")
	rawCookies := h.Values("Cookie")
	if len(rawCookies) == 0 {
		return
	}
	parsedReq := http.Request{Header: http.Header{"Cookie": rawCookies}}
	var kept []string
	for _, c := range parsedReq.Cookies() {
		if c.Name == auth.SessionCookieName || c.Name == auth.CSRFCookieName {
			continue
		}
		kept = append(kept, c.String())
	}
	h.Del("Cookie")
	if len(kept) > 0 {
		h.Set("Cookie", strings.Join(kept, "; "))
	}
}

func servePort(c *gin.Context, p ServiceProxy, subpath string) {
	// If the request is a WebSocket upgrade, handle it with raw TCP hijacking
	if isWebSocketRequest(c.Request) {
		handleWebSocketProxy(c, p, subpath)
		return
	}

	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{})

	targetURL, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%s", p.Target))
	if err != nil {
		httpx.RespondError(c, http.StatusInternalServerError, "invalid_proxy_target")
		return
	}

	prefix := "/proxy/" + p.Alias
	revProxy := httputil.NewSingleHostReverseProxy(targetURL)
	revProxy.FlushInterval = -1

	originalDirector := revProxy.Director
	revProxy.Director = func(req *http.Request) {
		originalDirector(req)
		req.URL.Path = subpath
		req.Host = targetURL.Host
		stripPlatformHeaders(req.Header)

		// Set forwarding headers
		req.Header.Set("X-Forwarded-Prefix", prefix)
		if clientIP, _, err := net.SplitHostPort(req.RemoteAddr); err == nil {
			if prior := req.Header.Get("X-Forwarded-For"); prior != "" {
				clientIP = prior + ", " + clientIP
			}
			req.Header.Set("X-Forwarded-For", clientIP)
		}
	}

	revProxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, proxyErr error) {
		log.Printf("proxy: upstream error for %s: %v", prefix, proxyErr)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":"bad_gateway"}`))
	}

	revProxy.ServeHTTP(c.Writer, c.Request)
}

func isWebSocketRequest(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

func handleWebSocketProxy(c *gin.Context, p ServiceProxy, subpath string) {
	backendAddr := fmt.Sprintf("127.0.0.1:%s", p.Target)
	backendConn, err := net.DialTimeout("tcp", backendAddr, 5*time.Second)
	if err != nil {
		log.Printf("proxy: websocket dial %s failed: %v", backendAddr, err)
		httpx.RespondError(c, http.StatusBadGateway, "bad_gateway")
		return
	}
	defer backendConn.Close()

	hijacker, ok := c.Writer.(http.Hijacker)
	if !ok {
		httpx.RespondError(c, http.StatusInternalServerError, "hijacking_not_supported")
		return
	}

	clientConn, clientBuf, err := hijacker.Hijack()
	if err != nil {
		log.Printf("proxy: websocket hijack failed: %v", err)
		httpx.RespondError(c, http.StatusInternalServerError, "hijack_failed")
		return
	}
	defer clientConn.Close()
	// Clear any server ReadTimeout/WriteTimeout deadlines inherited from the
	// HTTP listener before entering full-duplex WebSocket tunneling.
	_ = clientConn.SetDeadline(time.Time{})

	c.Request.URL.Path = subpath
	c.Request.Host = backendAddr
	stripPlatformHeaders(c.Request.Header)
	c.Request.Header.Set("X-Forwarded-Prefix", "/proxy/"+p.Alias)

	if err := c.Request.Write(backendConn); err != nil {
		return
	}

	// Bi-directional pipe
	errCh := make(chan error, 2)
	go func() {
		if clientBuf.Reader.Buffered() > 0 {
			buffered := make([]byte, clientBuf.Reader.Buffered())
			_, _ = clientBuf.Reader.Read(buffered)
			_, _ = backendConn.Write(buffered)
		}
		_, err := io.Copy(backendConn, clientConn)
		errCh <- err
	}()

	go func() {
		_, err := io.Copy(clientConn, backendConn)
		errCh <- err
	}()

	<-errCh
}
