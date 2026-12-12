package tools

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type sessionContextKey struct{}

type fileSnapshot struct {
	size    int64
	modTime time.Time
	hash    [32]byte
}

// SessionContext tracks per-session tool runtime state:
// 1. Read-before-edit file snapshots for optimistic concurrency checks.
// 2. A session-scoped temporary directory for spilled large tool outputs,
//    automatically cleaned up when the session/instance stops.
type SessionContext struct {
	mu        sync.Mutex
	tempDir   string
	tempSeq   int
	readFiles map[string]fileSnapshot
}

// NewSessionContext creates a new per-session tool context.
func NewSessionContext() *SessionContext {
	return &SessionContext{
		readFiles: make(map[string]fileSnapshot),
	}
}

// WithSessionContext attaches sc to ctx.
func WithSessionContext(ctx context.Context, sc *SessionContext) context.Context {
	if sc == nil {
		return ctx
	}
	return context.WithValue(ctx, sessionContextKey{}, sc)
}

// SessionContextFrom retrieves the SessionContext attached to ctx, or nil if none.
func SessionContextFrom(ctx context.Context) *SessionContext {
	if ctx == nil {
		return nil
	}
	sc, _ := ctx.Value(sessionContextKey{}).(*SessionContext)
	return sc
}

// RecordFileState records the observed file content hash and stat metadata for absPath.
func (sc *SessionContext) RecordFileState(absPath string, info os.FileInfo, content []byte) {
	if sc == nil || absPath == "" {
		return
	}
	clean := filepath.Clean(absPath)
	snap := fileSnapshot{
		hash: sha256.Sum256(content),
	}
	if info != nil {
		snap.size = info.Size()
		snap.modTime = info.ModTime()
	} else {
		snap.size = int64(len(content))
	}
	sc.mu.Lock()
	sc.readFiles[clean] = snap
	sc.mu.Unlock()
}

// CheckEditable verifies that absPath was previously read in this session and has
// not been modified externally since the last read or write.
func (sc *SessionContext) CheckEditable(absPath string, displayPath string, info os.FileInfo, currentContent []byte) error {
	if sc == nil {
		return nil
	}
	clean := filepath.Clean(absPath)
	sc.mu.Lock()
	snap, seen := sc.readFiles[clean]
	sc.mu.Unlock()

	if !seen {
		return fmt.Errorf("file %s has not been read yet; call read_file before editing or overwriting it", displayPath)
	}
	currentHash := sha256.Sum256(currentContent)
	if currentHash != snap.hash {
		return fmt.Errorf("file %s has been modified externally since it was last read; call read_file again before editing", displayPath)
	}
	if info != nil && snap.size != info.Size() {
		return fmt.Errorf("file %s size changed externally since it was last read; call read_file again before editing", displayPath)
	}
	return nil
}

// WriteTempOutput persists full tool output to a session-scoped temporary file.
func (sc *SessionContext) WriteTempOutput(prefix, content string) (string, error) {
	if sc == nil {
		f, err := os.CreateTemp("", "devplatform-tool-"+prefix+"-*.txt")
		if err != nil {
			return "", err
		}
		path := f.Name()
		_, werr := f.WriteString(content)
		cerr := f.Close()
		if werr != nil {
			return "", werr
		}
		if cerr != nil {
			return "", cerr
		}
		return path, nil
	}

	sc.mu.Lock()
	if sc.tempDir == "" {
		dir, err := os.MkdirTemp("", "devplatform-builtin-tools-*")
		if err != nil {
			sc.mu.Unlock()
			return "", err
		}
		sc.tempDir = dir
	}
	sc.tempSeq++
	seq := sc.tempSeq
	dir := sc.tempDir
	sc.mu.Unlock()

	filename := fmt.Sprintf("%s-%04d.txt", sanitizeTempPrefix(prefix), seq)
	fullPath := filepath.Join(dir, filename)
	if err := os.WriteFile(fullPath, []byte(content), 0o600); err != nil {
		return "", err
	}
	return fullPath, nil
}

// Close removes any session-scoped temporary directory and resets tracked state.
func (sc *SessionContext) Close() {
	if sc == nil {
		return
	}
	sc.mu.Lock()
	dir := sc.tempDir
	sc.tempDir = ""
	sc.readFiles = make(map[string]fileSnapshot)
	sc.mu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func sanitizeTempPrefix(s string) string {
	if s == "" {
		return "output"
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			out = append(out, c)
		} else {
			out = append(out, '-')
		}
	}
	return string(out)
}
