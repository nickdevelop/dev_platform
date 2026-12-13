package tools

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type gitignoreRule struct {
	baseRel string // slash-normalized relative dir from search root ("" for root)
	negated bool
	dirOnly bool
	hasSlash bool
	re      *regexp.Regexp
}

type gitignoreMatcher struct {
	rules []gitignoreRule
}

func loadGitignoreFile(dirRel, filePath string) []gitignoreRule {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	var rules []gitignoreRule
	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		negated := false
		if strings.HasPrefix(trimmed, "!") {
			negated = true
			trimmed = strings.TrimPrefix(trimmed, "!")
		}
		dirOnly := false
		if strings.HasSuffix(trimmed, "/") {
			dirOnly = true
			trimmed = strings.TrimSuffix(trimmed, "/")
		}
		trimmed = strings.TrimPrefix(trimmed, "/")
		if trimmed == "" {
			continue
		}
		hasSlash := strings.Contains(trimmed, "/")
		regexStr := globToRegex(trimmed)
		re, err := regexp.Compile(regexStr)
		if err != nil {
			continue
		}
		rules = append(rules, gitignoreRule{
			baseRel:  dirRel,
			negated:  negated,
			dirOnly:  dirOnly,
			hasSlash: hasSlash,
			re:       re,
		})
	}
	return rules
}

func (m *gitignoreMatcher) cloneWithDir(dirRel, dirPath string) *gitignoreMatcher {
	giPath := filepath.Join(dirPath, ".gitignore")
	newRules := loadGitignoreFile(dirRel, giPath)
	if len(newRules) == 0 {
		return m
	}
	combined := make([]gitignoreRule, 0, len(m.rules)+len(newRules))
	combined = append(combined, m.rules...)
	combined = append(combined, newRules...)
	return &gitignoreMatcher{rules: combined}
}

func (m *gitignoreMatcher) isIgnored(relSlash string, isDir bool) bool {
	if m == nil || len(m.rules) == 0 {
		return false
	}
	ignored := false
	baseName := pathBaseSlash(relSlash)
	for _, r := range m.rules {
		if r.dirOnly && !isDir {
			continue
		}
		subRel := relSlash
		if r.baseRel != "" {
			prefix := r.baseRel + "/"
			if !strings.HasPrefix(relSlash, prefix) {
				continue
			}
			subRel = strings.TrimPrefix(relSlash, prefix)
		}
		matched := false
		if r.hasSlash {
			matched = r.re.MatchString(subRel)
		} else {
			matched = r.re.MatchString(baseName) || r.re.MatchString(subRel)
		}
		if matched {
			ignored = !r.negated
		}
	}
	return ignored
}

func pathBaseSlash(slashPath string) string {
	if idx := strings.LastIndex(slashPath, "/"); idx >= 0 {
		return slashPath[idx+1:]
	}
	return slashPath
}
