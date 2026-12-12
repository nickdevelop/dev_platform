package textutil

import "testing"

func TestRedactSecrets(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Bearer secret-token-123", "[REDACTED]"},
		{"api_key=sk-abcdef123456", "api_key=[REDACTED]"},
		{`"token": "my-secret-val"`, `"token": "[REDACTED]"`},
		{"plain message", "plain message"},
	}
	for _, tc := range cases {
		if got := RedactSecrets(tc.in); got != tc.want {
			t.Errorf("RedactSecrets(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
