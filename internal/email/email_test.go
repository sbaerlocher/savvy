package email

import (
	"bufio"
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/smtp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSendMailWithClientUsesSenderDomainForEHLOWithoutTLS(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	commands := make(chan string, 8)
	serverErr := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(serverConn)
		write := func(response string) error {
			_, err := serverConn.Write([]byte(response + "\r\n"))
			return err
		}
		if err := write("220 relay.test ESMTP"); err != nil {
			serverErr <- err
			return
		}

		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				serverErr <- err
				return
			}
			line = strings.TrimRight(line, "\r\n")
			commands <- line

			switch {
			case strings.HasPrefix(line, "EHLO "):
				err = write("250 relay.test")
			case strings.HasPrefix(line, "MAIL FROM:") || strings.HasPrefix(line, "RCPT TO:"):
				err = write("250 accepted")
			case line == "DATA":
				err = write("354 send message")
				for err == nil {
					var bodyLine string
					bodyLine, err = reader.ReadString('\n')
					if strings.TrimRight(bodyLine, "\r\n") == "." {
						break
					}
				}
				if err == nil {
					err = write("250 queued")
				}
			case line == "QUIT":
				serverErr <- write("221 closing")
				return
			default:
				serverErr <- assert.AnError
				return
			}
			if err != nil {
				serverErr <- err
				return
			}
		}
	}()

	client, err := smtp.NewClient(clientConn, "relay.test")
	if !assert.NoError(t, err) {
		return
	}

	service := &SMTPEmailService{config: SMTPConfig{Host: "relay.test"}, ehloHost: "example.com"}
	err = service.sendMailWithClient(client, nil, "sender@example.com", "recipient@example.com", []byte("Subject: test\r\n\r\nbody"), false)
	assert.NoError(t, err)
	assert.Equal(t, "EHLO example.com", <-commands)
	assert.Equal(t, "MAIL FROM:<sender@example.com>", <-commands)
	assert.Equal(t, "RCPT TO:<recipient@example.com>", <-commands)
	assert.Equal(t, "DATA", <-commands)
	assert.Equal(t, "QUIT", <-commands)
	assert.NoError(t, <-serverErr)
}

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
