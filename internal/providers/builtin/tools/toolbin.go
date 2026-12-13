package tools

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"devplatform/internal/core/platform"
)

const (
	envDisableToolDownload = "DEV_PLATFORM_DISABLE_TOOL_DOWNLOAD"
	toolInstallCooldown    = 10 * time.Minute
	toolLookupTimeout      = 10 * time.Second
	toolDownloadTimeout    = 120 * time.Second
	maxToolArchiveBytes    = 64 * 1024 * 1024
)

type externalToolSpec struct {
	id                 string
	repo               string
	binaryBaseName     string
	systemBinaryNames  []string
	tagPrefix          string
	buildArchiveName   func(version, target string) string
}

var supportedToolSpecs = map[string]externalToolSpec{
	"fd": {
		id:                "fd",
		repo:              "sharkdp/fd",
		binaryBaseName:    "fd",
		systemBinaryNames: []string{"fd", "fdfind"},
		tagPrefix:         "v",
		buildArchiveName: func(version, target string) string {
			return fmt.Sprintf("fd-v%s-%s", version, target)
		},
	},
	"rg": {
		id:                "rg",
		repo:              "BurntSushi/ripgrep",
		binaryBaseName:    "rg",
		systemBinaryNames: []string{"rg"},
		tagPrefix:         "",
		buildArchiveName: func(version, target string) string {
			return fmt.Sprintf("ripgrep-%s-%s", version, target)
		},
	},
}

// toolBinManager locates host/managed binaries (rg, fd) and optionally
// downloads missing ones asynchronously into <dataDir>/bin without blocking callers.
type toolBinManager struct {
	dataDir             string
	disableAutoDownload bool
	httpClient          *http.Client
	releaseBaseURL      string // default "https://github.com"

	mu          sync.Mutex
	inFlight    map[string]bool
	lastAttempt map[string]time.Time
}

func newToolBinManager(dataDir string, disableAutoDownload bool) *toolBinManager {
	if strings.TrimSpace(dataDir) == "" {
		if dir, err := platform.New().Dirs().DataDir(); err == nil {
			dataDir = dir
		}
	}
	if !disableAutoDownload {
		disableAutoDownload = isAutoDownloadDisabledEnv()
	}
	return &toolBinManager{
		dataDir:             strings.TrimSpace(dataDir),
		disableAutoDownload: disableAutoDownload,
		httpClient:          &http.Client{Timeout: toolDownloadTimeout},
		releaseBaseURL:      "https://github.com",
		inFlight:            make(map[string]bool),
		lastAttempt:         make(map[string]time.Time),
	}
}

func isAutoDownloadDisabledEnv() bool {
	val := strings.TrimSpace(strings.ToLower(os.Getenv(envDisableToolDownload)))
	return val == "1" || val == "true" || val == "yes"
}

func hostOSArch() (goos, goarch string) {
	parts := strings.SplitN(platform.OSArch(), "/", 2)
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return "", ""
}

func releaseTargetForHost() (target string, exeSuffix string, ok bool) {
	goos, goarch := hostOSArch()
	var archStr string
	switch goarch {
	case "amd64":
		archStr = "x86_64"
	case "arm64":
		archStr = "aarch64"
	default:
		return "", "", false
	}
	switch goos {
	case "darwin":
		return archStr + "-apple-darwin.tar.gz", "", true
	case "linux":
		return archStr + "-unknown-linux-musl.tar.gz", "", true
	case "windows":
		return archStr + "-pc-windows-msvc.zip", ".exe", true
	default:
		return "", "", false
	}
}

func (m *toolBinManager) binDir() string {
	if m == nil || m.dataDir == "" {
		return ""
	}
	return filepath.Join(m.dataDir, "bin")
}

// Resolve returns an executable path for toolID ("rg" or "fd") if immediately
// available (system PATH first, then managed <dataDir>/bin). If not found, it
// returns "" immediately and triggers a non-blocking background download when enabled.
func (m *toolBinManager) Resolve(toolID string) string {
	spec, ok := supportedToolSpecs[toolID]
	if !ok {
		return ""
	}

	execPort := platform.New().Executables()
	for _, sysName := range spec.systemBinaryNames {
		if p, err := execPort.Resolve(sysName); err == nil && p != "" {
			return p
		}
	}

	goos, _ := hostOSArch()
	exeSuffix := ""
	if goos == "windows" {
		exeSuffix = ".exe"
	}
	if binDir := m.binDir(); binDir != "" {
		localPath := filepath.Join(binDir, spec.binaryBaseName+exeSuffix)
		if info, err := os.Stat(localPath); err == nil && !info.IsDir() {
			return localPath
		}
	}

	m.triggerBackgroundInstall(spec)
	return ""
}

func (m *toolBinManager) triggerBackgroundInstall(spec externalToolSpec) {
	if m == nil || m.disableAutoDownload || m.binDir() == "" {
		return
	}
	target, exeSuffix, ok := releaseTargetForHost()
	if !ok {
		return
	}

	now := time.Now()
	m.mu.Lock()
	if m.inFlight[spec.id] {
		m.mu.Unlock()
		return
	}
	if last, seen := m.lastAttempt[spec.id]; seen && now.Sub(last) < toolInstallCooldown {
		m.mu.Unlock()
		return
	}
	m.inFlight[spec.id] = true
	m.lastAttempt[spec.id] = now
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			delete(m.inFlight, spec.id)
			m.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), toolDownloadTimeout)
		defer cancel()
		_ = m.installBinary(ctx, spec, target, exeSuffix)
	}()
}

func (m *toolBinManager) installBinary(ctx context.Context, spec externalToolSpec, target, exeSuffix string) error {
	binDir := m.binDir()
	if binDir == "" {
		return errors.New("empty bin directory")
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}

	version, err := m.fetchLatestVersion(ctx, spec.repo)
	if err != nil {
		return err
	}
	assetName := spec.buildArchiveName(version, target)
	tag := spec.tagPrefix + version
	baseURL := strings.TrimRight(m.releaseBaseURL, "/")
	downloadURL := fmt.Sprintf("%s/%s/releases/download/%s/%s", baseURL, spec.repo, tag, assetName)

	archiveBytes, err := m.downloadBytes(ctx, downloadURL)
	if err != nil {
		return err
	}

	binaryFileName := spec.binaryBaseName + exeSuffix
	var extracted []byte
	if strings.HasSuffix(assetName, ".tar.gz") {
		extracted, err = extractFromTarGz(archiveBytes, binaryFileName)
	} else if strings.HasSuffix(assetName, ".zip") {
		extracted, err = extractFromZip(archiveBytes, binaryFileName)
	} else {
		return fmt.Errorf("unsupported archive format: %s", assetName)
	}
	if err != nil {
		return err
	}

	destPath := filepath.Join(binDir, binaryFileName)
	tmpFile, err := os.CreateTemp(binDir, binaryFileName+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(extracted); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

func (m *toolBinManager) fetchLatestVersion(ctx context.Context, repo string) (string, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, toolLookupTimeout)
	defer cancel()

	baseURL := strings.TrimRight(m.releaseBaseURL, "/")
	req, err := http.NewRequestWithContext(lookupCtx, http.MethodGet, fmt.Sprintf("%s/%s/releases/latest", baseURL, repo), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "dev_platform-builtin-agent")

	noRedirectClient := &http.Client{
		Timeout: toolLookupTimeout,
		Transport: m.httpClient.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := noRedirectClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))

	loc := resp.Header.Get("Location")
	if resp.StatusCode < 300 || resp.StatusCode >= 400 || loc == "" {
		return "", fmt.Errorf("unexpected release lookup status %d for %s", resp.StatusCode, repo)
	}
	if !strings.Contains(loc, "/releases/tag/") {
		return "", fmt.Errorf("unexpected redirect location %q", loc)
	}
	tag := path.Base(strings.TrimRight(loc, "/"))
	tag = strings.TrimPrefix(tag, "v")
	if tag == "" || tag == "." {
		return "", fmt.Errorf("empty release tag in %q", loc)
	}
	return tag, nil
}

func (m *toolBinManager) downloadBytes(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "dev_platform-builtin-agent")

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("download failed with HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxToolArchiveBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxToolArchiveBytes {
		return nil, fmt.Errorf("archive exceeds %d byte cap", maxToolArchiveBytes)
	}
	return data, nil
}

func extractFromTarGz(archive []byte, binaryFileName string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if path.Base(hdr.Name) == binaryFileName {
			return io.ReadAll(io.LimitReader(tr, maxToolArchiveBytes))
		}
	}
	return nil, fmt.Errorf("binary %q not found in tar.gz archive", binaryFileName)
}

func extractFromZip(archive []byte, binaryFileName string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if path.Base(filepath.ToSlash(f.Name)) == binaryFileName {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(io.LimitReader(rc, maxToolArchiveBytes))
		}
	}
	return nil, fmt.Errorf("binary %q not found in zip archive", binaryFileName)
}
