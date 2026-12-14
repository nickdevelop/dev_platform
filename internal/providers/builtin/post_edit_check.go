package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"devplatform/internal/providers/builtin/tools"
)

const maxPostEditWarnings = 5

func extractEditedFilePath(inputJSON string) string {
	var args struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(inputJSON), &args); err != nil {
		return ""
	}
	return strings.TrimSpace(args.Path)
}

// runPostEditCheck performs a fast, single-file static syntax check right after
// edit/write succeeds so syntax errors are caught in the same step without
// triggering cross-file false alarms during multi-file refactors.
func runPostEditCheck(ctx context.Context, workDir, displayPath string) string {
	if strings.TrimSpace(displayPath) == "" {
		return ""
	}
	targetPath, err := tools.SafeResolveWritePath(workDir, displayPath)
	if err != nil {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(targetPath))
	switch ext {
	case ".go":
		fset := token.NewFileSet()
		if _, parseErr := parser.ParseFile(fset, targetPath, nil, parser.AllErrors); parseErr != nil {
			return formatPostEditWarning(displayPath, parseErr.Error())
		}
	case ".json":
		raw, rerr := os.ReadFile(targetPath)
		if rerr != nil {
			return ""
		}
		var v any
		if jerr := json.Unmarshal(raw, &v); jerr != nil {
			return formatPostEditWarning(displayPath, jerr.Error())
		}
	case ".sh":
		shPath, lookErr := exec.LookPath("sh")
		if lookErr != nil {
			return ""
		}
		checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		out, cerr := exec.CommandContext(checkCtx, shPath, "-n", targetPath).CombinedOutput()
		if cerr != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = cerr.Error()
			}
			return formatPostEditWarning(displayPath, msg)
		}
	}
	return ""
}

func formatPostEditWarning(path, detail string) string {
	lines := strings.Split(strings.TrimSpace(detail), "\n")
	if len(lines) > maxPostEditWarnings {
		lines = append(lines[:maxPostEditWarnings], fmt.Sprintf("...（共省略其余 %d 行错误）", len(lines)-maxPostEditWarnings))
	}
	return fmt.Sprintf("\n\n[改后语法检查警告 · %s]\n%s\n请立即修复上述语法问题再继续后续修改。", path, strings.Join(lines, "\n"))
}

// isCodeMutationTool reports whether toolName modifies workspace files.
func isCodeMutationTool(toolName string) bool {
	return toolName == tools.ToolWrite || toolName == tools.ToolEdit
}

// shouldRequirePostEditVerify reports whether a modified path warrants a
// verification command (code/config/script) rather than plain prose docs.
func shouldRequirePostEditVerify(path string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(path)))
	switch ext {
	case "", ".md", ".txt", ".rst", ".adoc", ".puml", ".uml", ".svg", ".png":
		return false
	default:
		return true
	}
}
