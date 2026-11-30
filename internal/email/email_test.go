package email

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSanitizeHeader(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"normal@example.com", "normal@example.com"},
		{"evil\r\nBcc: target@evil.com", "evilBcc: target@evil.com"},
		{"evil\nX-Header: injected", "evilX-Header: injected"},
		{"evil\rX-Header: injected", "evilX-Header: injected"},
		{"multi\r\n\r\ninjection", "multiinjection"},
		{"", ""},
		{"no-special-chars", "no-special-chars"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.expected, sanitizeHeader(tt.input))
	}
}

// captureLog redirects the default slog logger into a buffer for one test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// The log-based fallback is what runs whenever SMTP is unset, in production
// too. One-time tokens must never reach the log there.
func TestLogEmailService_RedactsTokenLinksByDefault(t *testing.T) {
	buf := captureLog(t)
	svc := NewLogEmailService()
	ctx := context.Background()

	assert.NoError(t, svc.SendPasswordReset(ctx, "u@example.com", "U", "https://app.example/reset-password?token=RESETSECRET", "1h", "en"))
	assert.NoError(t, svc.SendEmailVerification(ctx, "u@example.com", "U", "https://app.example/verify-email?token=VERIFYSECRET", "en"))
	assert.NoError(t, svc.SendExpiryReminder(ctx, "u@example.com", "U", ExpiryReminderData{}, "https://app.example/unsubscribe?token=UNSUBSECRET", "en"))

	out := buf.String()
	assert.NotContains(t, out, "RESETSECRET")
	assert.NotContains(t, out, "VERIFYSECRET")
	assert.NotContains(t, out, "UNSUBSECRET")
	assert.Contains(t, out, "Email: Password Reset", "the mail itself is still logged")
}

func TestLogEmailService_LogsLinksInDevelopment(t *testing.T) {
	buf := captureLog(t)
	svc := NewLogEmailService()
	svc.LogLinks = true

	assert.NoError(t, svc.SendPasswordReset(context.Background(), "u@example.com", "U", "https://app.example/reset-password?token=RESETSECRET", "1h", "en"))

	assert.Contains(t, buf.String(), "RESETSECRET")
}
