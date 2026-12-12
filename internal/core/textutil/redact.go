package textutil

import "regexp"

// secretPatterns are the credential shapes redacted from operator-visible text
// and error messages. They are deliberately conservative so ordinary diagnostics
// and logs remain readable.
var secretPatterns = []struct {
	re          *regexp.Regexp
	replacement string
}{
	{
		re:          regexp.MustCompile(`(?i)\b(?:sk|rk|pk|ghp|gho|glpat)-[A-Za-z0-9._-]{6,}`),
		replacement: "[REDACTED]",
	},
	{
		re:          regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/-]+=*`),
		replacement: "[REDACTED]",
	},
	{
		re:          regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|auth[_-]?token|token|secret|password)\b(["']?\s*[=:]\s*["']?)[^\s"',]+`),
		replacement: "$1$2[REDACTED]",
	},
}

// RedactSecrets masks credential-shaped values in text so secrets never leak
// into error messages, diagnostics, or logs.
func RedactSecrets(value string) string {
	for _, pattern := range secretPatterns {
		value = pattern.re.ReplaceAllString(value, pattern.replacement)
	}
	return value
}
