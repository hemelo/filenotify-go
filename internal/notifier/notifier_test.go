package notifier

import "testing"

func TestRedactURL(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "Normal URL",
			input:    "https://example.com/webhook",
			expected: "https://example.com/webhook",
		},
		{
			name:     "URL with Query Params",
			input:    "https://example.com/webhook?token=secret123&id=5",
			expected: "https://example.com/webhook?redacted",
		},
		{
			name:     "URL with User/Pass",
			input:    "https://user:password@example.com/webhook",
			expected: "https://redacted:redacted@example.com/webhook",
		},
		{
			name:     "Combined",
			input:    "https://user:pass@example.com/path?query=secret",
			expected: "https://redacted:redacted@example.com/path?redacted",
		},
		{
			name:     "Invalid URL",
			input:    "://invalid-url",
			expected: "invalid-url",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RedactURL(tt.input)
			if got != tt.expected {
				t.Errorf("RedactURL(%q) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}
