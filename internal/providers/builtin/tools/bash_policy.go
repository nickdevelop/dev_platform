package tools

import (
	"encoding/json"
	"strings"
)

// IsSafeReadOnlyBashCommand reports whether a bash command is a single,
// side-effect-free inspection command that can bypass interactive approval
// prompts in confirm mode. Any shell chaining, redirection, subshell, or
// potentially mutating flag returns false conservatively.
func IsSafeReadOnlyBashCommand(cmd string) bool {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" || len(trimmed) > 512 {
		return false
	}
	if strings.ContainsAny(trimmed, "\r\n|;&><`$()") {
		return false
	}

	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return false
	}
	for _, f := range fields[1:] {
		lower := strings.ToLower(f)
		if lower == "-exec" || lower == "-execdir" || lower == "-delete" || lower == "--delete" ||
			lower == "-i" || lower == "--in-place" {
			return false
		}
	}

	prog := strings.ToLower(fields[0])
	switch prog {
	case "pwd", "whoami", "id", "uname", "date", "which", "whereis", "ls", "dir", "cat", "head", "tail", "wc", "stat":
		return true
	case "go":
		if len(fields) < 2 {
			return false
		}
		switch strings.ToLower(fields[1]) {
		case "version", "env", "list":
			return true
		default:
			return false
		}
	case "node", "npm", "pnpm", "yarn", "python", "python3", "rustc", "cargo":
		return len(fields) == 2 && (fields[1] == "-v" || fields[1] == "--version")
	case "git":
		if len(fields) < 2 {
			return false
		}
		sub := strings.ToLower(fields[1])
		switch sub {
		case "status", "diff", "log", "show", "rev-parse", "ls-files":
			return true
		case "branch":
			// Only read-only branch listing (no -D / -d / -m / -M / creating new branches).
			for _, f := range fields[2:] {
				if !strings.HasPrefix(f, "-") {
					return false
				}
				switch f {
				case "-a", "--all", "-r", "--remotes", "-v", "-vv", "--list", "--show-current":
				default:
					return false
				}
			}
			return true
		default:
			return false
		}
	default:
		return false
	}
}

// IsHighRiskBashCommand reports whether a command contains patterns that are
// destructive or hard to reverse so approval cards can warn the user clearly.
func IsHighRiskBashCommand(cmd string) bool {
	lower := strings.ToLower(cmd)
	riskPatterns := []string{
		"rm -rf",
		"rm -fr",
		"git reset --hard",
		"git checkout .",
		"git checkout --",
		"git clean -f",
		"git push --force",
		"git push -f",
		"chmod -r",
		"chown -r",
		"kill -9",
		"pkill",
		"drop table",
		"truncate table",
	}
	for _, p := range riskPatterns {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// ExtractBashCommand extracts the command string from bash tool JSON arguments.
func ExtractBashCommand(inputJSON string) string {
	var args struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal([]byte(inputJSON), &args); err != nil {
		return ""
	}
	return strings.TrimSpace(args.Command)
}
