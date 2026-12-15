package knowledge

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/goccy/go-yaml"

	"devplatform/internal/app/paths"
)

func validateSlug(slug string) (string, error) {
	s := strings.TrimSpace(slug)
	if !SlugPattern.MatchString(s) {
		return "", fmt.Errorf("%w: %q", ErrInvalidSlug, slug)
	}
	return s, nil
}

func validateBaseName(name string) (string, error) {
	n := strings.TrimSpace(name)
	if n == "" || strings.ContainsRune(n, 0) || len([]rune(n)) > 80 {
		return "", fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	return n, nil
}

func validateNodeName(name string) (string, error) {
	n := strings.TrimSpace(name)
	if n == "" || n == "." || n == ".." || strings.HasPrefix(n, ".") ||
		strings.ContainsAny(n, `/\`) || strings.ContainsRune(n, 0) ||
		strings.EqualFold(n, AgentsMDFilename) {
		return "", fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	return n, nil
}

// cleanRelPath normalizes a knowledge-base-relative path and rejects traversal or hidden segments.
func cleanRelPath(raw string, allowEmpty bool) (string, error) {
	normalized := strings.TrimSpace(strings.ReplaceAll(raw, `\`, `/`))
	normalized = strings.TrimPrefix(normalized, "/")
	if normalized == "" || normalized == "." {
		if allowEmpty {
			return "", nil
		}
		return "", fmt.Errorf("%w: empty path", ErrInvalidPath)
	}
	if strings.ContainsRune(normalized, 0) {
		return "", fmt.Errorf("%w: NUL byte", ErrInvalidPath)
	}
	parts := strings.Split(normalized, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return "", fmt.Errorf("%w: %q", ErrInvalidPath, raw)
		}
		cleanParts = append(cleanParts, seg)
	}
	joined := strings.Join(cleanParts, "/")
	if strings.EqualFold(joined, AgentsMDFilename) {
		return "", fmt.Errorf("%w: %q is reserved", ErrInvalidPath, raw)
	}
	return joined, nil
}

// resolveWithinDir safely resolves rel inside baseDir using canonical symlink resolution.
func resolveWithinDir(baseDir, rel string) (string, error) {
	canonBase, err := paths.Resolve(baseDir)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrPathEscaped, err)
	}
	if rel == "" {
		return canonBase, nil
	}
	target := filepath.Clean(filepath.Join(canonBase, filepath.FromSlash(rel)))
	canonTarget, err := paths.Resolve(target)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrPathEscaped, err)
	}
	if canonTarget != canonBase && !strings.HasPrefix(canonTarget, canonBase+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q", ErrPathEscaped, rel)
	}
	return canonTarget, nil
}

func (s *Service) resolveKBDir(slug string) (string, error) {
	validSlug, err := validateSlug(slug)
	if err != nil {
		return "", err
	}
	return resolveWithinDir(s.rootDir, validSlug)
}

func scanTreeDir(kbDir, relPrefix string) ([]TreeNode, int, error) {
	currentDir := kbDir
	if relPrefix != "" {
		currentDir = filepath.Join(kbDir, filepath.FromSlash(relPrefix))
	}
	entries, err := os.ReadDir(currentDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []TreeNode{}, 0, nil
		}
		return nil, 0, fmt.Errorf("knowledge: read dir %q: %w", currentDir, err)
	}

	nodes := make([]TreeNode, 0, len(entries))
	totalDocs := 0
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if relPrefix == "" && strings.EqualFold(name, AgentsMDFilename) {
			continue
		}
		// Skip symlinks pointing outside the KB directory.
		fullPath := filepath.Join(currentDir, name)
		relPath := name
		if relPrefix != "" {
			relPath = relPrefix + "/" + name
		}
		if _, err := resolveWithinDir(kbDir, relPath); err != nil {
			continue
		}
		info, err := os.Stat(fullPath)
		if err != nil {
			continue
		}
		if info.IsDir() {
			children, childDocs, err := scanTreeDir(kbDir, relPath)
			if err != nil {
				return nil, 0, err
			}
			totalDocs += childDocs
			nodes = append(nodes, TreeNode{
				Type:     "folder",
				Name:     name,
				Path:     relPath,
				Children: children,
			})
			continue
		}
		if !isAllowedExt(name) {
			continue
		}
		totalDocs++
		nodes = append(nodes, TreeNode{
			Type:      "file",
			Name:      name,
			Path:      relPath,
			UpdatedAt: info.ModTime().Local().Format("2006-01-02 15:04"),
		})
	}

	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Type != nodes[j].Type {
			return nodes[i].Type == "folder"
		}
		li := strings.ToLower(nodes[i].Name)
		lj := strings.ToLower(nodes[j].Name)
		if li != lj {
			return li < lj
		}
		return nodes[i].Name < nodes[j].Name
	})
	return nodes, totalDocs, nil
}

func countMarkdownFiles(kbDir string) int {
	_, count, err := scanTreeDir(kbDir, "")
	if err != nil {
		return 0
	}
	return count
}

func writeFileAtomic(targetPath string, data []byte) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("knowledge: mkdir %q: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".kb-tmp-*")
	if err != nil {
		return fmt.Errorf("knowledge: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("knowledge: write temp file: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("knowledge: chmod temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("knowledge: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, targetPath); err != nil {
		return fmt.Errorf("knowledge: rename temp file: %w", err)
	}
	cleanup = false
	return nil
}

// parseFrontmatter extracts YAML frontmatter from raw Markdown if present.
func parseFrontmatter(raw string) (Frontmatter, string) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return Frontmatter{}, raw
	}
	rest := normalized[4:]
	endIdx := strings.Index(rest, "\n---\n")
	closingLen := 5
	if endIdx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			endIdx = len(rest) - 4
			closingLen = 4
		} else {
			return Frontmatter{}, raw
		}
	}
	yamlBlock := rest[:endIdx]
	var fm Frontmatter
	if err := yaml.Unmarshal([]byte(yamlBlock), &fm); err != nil {
		return Frontmatter{}, raw
	}
	body := strings.TrimLeft(rest[endIdx+closingLen:], "\n")
	return fm, body
}

func renderFrontmatterBlock(fm Frontmatter) (string, error) {
	raw, err := yaml.Marshal(fm)
	if err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "{}" {
		return "", nil
	}
	return "---\n" + trimmed + "\n---\n\n", nil
}

func buildSafeSlug(raw string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if r >= 'A' && r <= 'Z' {
				r = r + ('a' - 'A')
			}
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || unicode.IsSpace(r) || r == '/' || r == '\\':
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= 64 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "note"
	}
	return out
}

func sameOrChildPath(parent, candidate string) bool {
	if parent == candidate {
		return true
	}
	return strings.HasPrefix(candidate, parent+string(filepath.Separator))
}

func formatDisplayTime(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04")
}

func mergeInboxContent(input SaveToInboxInput, now time.Time) (string, error) {
	existingFM, body := parseFrontmatter(input.Content)
	merged := Frontmatter{
		Title:         strings.TrimSpace(existingFM.Title),
		CreatedAt:     strings.TrimSpace(existingFM.CreatedAt),
		SourceSession: strings.TrimSpace(existingFM.SourceSession),
		Tags:          existingFM.Tags,
	}
	if merged.Title == "" {
		merged.Title = strings.TrimSpace(input.Title)
	}
	if merged.CreatedAt == "" {
		merged.CreatedAt = formatDisplayTime(now)
	}
	if merged.SourceSession == "" && strings.TrimSpace(input.SourceSession) != "" {
		merged.SourceSession = strings.TrimSpace(input.SourceSession)
	}
	if len(merged.Tags) == 0 && len(input.Tags) > 0 {
		seen := make(map[string]bool, len(input.Tags))
		for _, tag := range input.Tags {
			t := strings.TrimSpace(tag)
			if t != "" && !seen[t] {
				seen[t] = true
				merged.Tags = append(merged.Tags, t)
			}
		}
	}

	header, err := renderFrontmatterBlock(merged)
	if err != nil {
		return "", err
	}
	cleanBody := strings.TrimLeft(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	if cleanBody == "" {
		cleanBody = "# " + merged.Title + "\n"
	}
	if !strings.HasSuffix(cleanBody, "\n") {
		cleanBody += "\n"
	}
	var out bytes.Buffer
	out.WriteString(header)
	out.WriteString(cleanBody)
	return out.String(), nil
}
