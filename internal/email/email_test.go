package email

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/smtp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestSendMailWithClientUsesSenderDomainForEHLOWithoutTLS(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer func() { _ = clientConn.Close() }()
	defer func() { _ = serverConn.Close() }()

	commands := make(chan string, 8)
	serverErr := make(chan error, 1)
	go func() {
		defer close(commands)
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
				serverErr <- errors.New("unexpected SMTP command")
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
	_ = clientConn.Close()
	assert.Equal(t, "EHLO example.com", receiveSMTPCommand(t, commands))
	assert.Equal(t, "MAIL FROM:<sender@example.com>", receiveSMTPCommand(t, commands))
	assert.Equal(t, "RCPT TO:<recipient@example.com>", receiveSMTPCommand(t, commands))
	assert.Equal(t, "DATA", receiveSMTPCommand(t, commands))
	assert.Equal(t, "QUIT", receiveSMTPCommand(t, commands))
	assert.NoError(t, <-serverErr)
}

func TestSendMailWithClientUsesSTARTTLSBeforeAuthWhenAvailable(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	commands := make(chan string, 2)
	go func() {
		defer close(commands)
		defer func() { _ = serverConn.Close() }()
		reader := bufio.NewReader(serverConn)
		_, _ = serverConn.Write([]byte("220 relay.test ESMTP\r\n"))
		line, _ := reader.ReadString('\n')
		commands <- strings.TrimRight(line, "\r\n")
		_, _ = serverConn.Write([]byte("250-relay.test\r\n250-STARTTLS\r\n250 AUTH PLAIN\r\n"))
		line, _ = reader.ReadString('\n')
		commands <- strings.TrimRight(line, "\r\n")
		_, _ = serverConn.Write([]byte("220 ready to start TLS\r\n"))
	}()

	client, err := smtp.NewClient(clientConn, "relay.test")
	if !assert.NoError(t, err) {
		_ = clientConn.Close()
		return
	}
	service := &SMTPEmailService{config: SMTPConfig{Host: "relay.test"}, ehloHost: "example.com"}
	err = service.sendMailWithClient(client, smtp.PlainAuth("", "user", "secret", "relay.test"), "sender@example.com", "recipient@example.com", nil, false)
	_ = clientConn.Close()
	assert.ErrorContains(t, err, "STARTTLS failed")
	assert.Equal(t, "EHLO example.com", receiveSMTPCommand(t, commands))
	assert.Equal(t, "STARTTLS", receiveSMTPCommand(t, commands))
}

func TestSendMailWithClientReportsMissingAUTHExtension(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	commands := make(chan string, 1)
	go func() {
		defer close(commands)
		defer func() { _ = serverConn.Close() }()
		reader := bufio.NewReader(serverConn)
		_, _ = serverConn.Write([]byte("220 relay.test ESMTP\r\n"))
		line, _ := reader.ReadString('\n')
		commands <- strings.TrimRight(line, "\r\n")
		_, _ = serverConn.Write([]byte("250 relay.test\r\n"))
	}()

	client, err := smtp.NewClient(clientConn, "relay.test")
	if !assert.NoError(t, err) {
		_ = clientConn.Close()
		return
	}
	service := &SMTPEmailService{config: SMTPConfig{Host: "relay.test"}, ehloHost: "example.com"}
	err = service.sendMailWithClient(client, smtp.PlainAuth("", "user", "secret", "relay.test"), "sender@example.com", "recipient@example.com", nil, false)
	_ = clientConn.Close()
	assert.EqualError(t, err, "smtp: server doesn't support AUTH")
	assert.Equal(t, "EHLO example.com", receiveSMTPCommand(t, commands))
}

func receiveSMTPCommand(t *testing.T, commands <-chan string) string {
	t.Helper()
	select {
	case command, ok := <-commands:
		if !ok {
			t.Fatal("SMTP server stopped before sending the expected command")
		}
		return command
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SMTP command")
		return ""
	}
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
