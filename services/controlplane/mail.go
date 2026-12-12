package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	defaultBrevoEndpoint = "https://api.brevo.com/v3/smtp/email"
	defaultMailFromName  = "Relay"
	brevoHTTPTimeout     = 10 * time.Second
)

// EmailSender sends transactional emails for account verification and recovery.
type EmailSender interface {
	Send(ctx context.Context, to, subject, textBody, htmlBody string) error
}

// NewEmailSenderFromEnv builds an EmailSender from RELAY_MAIL_* environment variables.
// When RELAY_MAIL_DRIVER=brevo, required settings are validated immediately (fail-fast).
func NewEmailSenderFromEnv(logger *slog.Logger) (EmailSender, error) {
	driver := strings.ToLower(strings.TrimSpace(os.Getenv("RELAY_MAIL_DRIVER")))
	if driver == "" {
		driver = "console"
	}
	switch driver {
	case "console":
		return &ConsoleEmailSender{Out: os.Stdout}, nil
	case "brevo":
		apiKey := strings.TrimSpace(os.Getenv("RELAY_BREVO_API_KEY"))
		if apiKey == "" {
			return nil, errors.New("RELAY_BREVO_API_KEY is required when RELAY_MAIL_DRIVER=brevo")
		}
		fromEmail := normalizeEmail(os.Getenv("RELAY_MAIL_FROM_EMAIL"))
		if !validEmail(fromEmail) {
			return nil, errors.New("valid RELAY_MAIL_FROM_EMAIL is required when RELAY_MAIL_DRIVER=brevo")
		}
		fromName := strings.TrimSpace(os.Getenv("RELAY_MAIL_FROM_NAME"))
		if fromName == "" {
			fromName = defaultMailFromName
		}
		return &BrevoEmailSender{
			APIKey:    apiKey,
			FromEmail: fromEmail,
			FromName:  fromName,
			Endpoint:  defaultBrevoEndpoint,
			Client:    &http.Client{Timeout: brevoHTTPTimeout},
			Logger:    logger,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported RELAY_MAIL_DRIVER %q (expected console or brevo)", driver)
	}
}

var sixDigitPattern = regexp.MustCompile(`\b[0-9]{6}\b`)

func extractSixDigitCode(text string) string {
	return sixDigitPattern.FindString(text)
}

// ConsoleEmailSender prints outgoing emails to stdout (or Out) without making network requests.
type ConsoleEmailSender struct {
	Out io.Writer
	mu  sync.Mutex
}

func (c *ConsoleEmailSender) Send(_ context.Context, to, subject, textBody, _ string) error {
	out := c.Out
	if out == nil {
		out = os.Stdout
	}
	code := extractSixDigitCode(textBody)
	c.mu.Lock()
	defer c.mu.Unlock()
	var buf strings.Builder
	buf.WriteString("\n============================================================\n")
	buf.WriteString("[RELAY MAIL - CONSOLE DRIVER]\n")
	buf.WriteString("To:      " + to + "\n")
	buf.WriteString("Subject: " + subject + "\n")
	if code != "" {
		buf.WriteString("Code:    " + code + "\n")
	}
	buf.WriteString("------------------------------------------------------------\n")
	buf.WriteString(strings.TrimSpace(textBody) + "\n")
	buf.WriteString("============================================================\n")
	_, err := io.WriteString(out, buf.String())
	return err
}

// BrevoEmailSender sends transactional emails via the Brevo REST API.
type BrevoEmailSender struct {
	APIKey    string
	FromEmail string
	FromName  string
	Endpoint  string
	Client    *http.Client
	Logger    *slog.Logger
}

type brevoAddress struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email"`
}

type brevoPayload struct {
	Sender      brevoAddress   `json:"sender"`
	To          []brevoAddress `json:"to"`
	Subject     string         `json:"subject"`
	TextContent string         `json:"textContent"`
	HTMLContent string         `json:"htmlContent"`
}

func (b *BrevoEmailSender) Send(ctx context.Context, to, subject, textBody, htmlBody string) error {
	endpoint := b.Endpoint
	if endpoint == "" {
		endpoint = defaultBrevoEndpoint
	}
	fromName := b.FromName
	if fromName == "" {
		fromName = defaultMailFromName
	}
	client := b.Client
	if client == nil {
		client = &http.Client{Timeout: brevoHTTPTimeout}
	}
	logger := b.Logger
	if logger == nil {
		logger = slog.Default()
	}

	payload, err := json.Marshal(brevoPayload{
		Sender:      brevoAddress{Name: fromName, Email: b.FromEmail},
		To:          []brevoAddress{{Email: to}},
		Subject:     subject,
		TextContent: textBody,
		HTMLContent: htmlBody,
	})
	if err != nil {
		return fmt.Errorf("marshal brevo request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build brevo request: %w", err)
	}
	req.Header.Set("api-key", b.APIKey)
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "application/json")

	res, err := client.Do(req)
	if err != nil {
		logger.Error("brevo email delivery failed", "error", err)
		return fmt.Errorf("brevo delivery failed: %w", err)
	}
	defer res.Body.Close()

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		logger.Error("brevo api rejected email", "status", res.StatusCode, "body", strings.TrimSpace(string(body)))
		return fmt.Errorf("brevo api returned status %d", res.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	return nil
}

// SentEmail records an email captured by MemoryEmailSender.
type SentEmail struct {
	To       string
	Subject  string
	TextBody string
	HTMLBody string
	Code     string
}

// MemoryEmailSender is an in-memory EmailSender for unit and integration tests.
type MemoryEmailSender struct {
	mu       sync.Mutex
	messages []SentEmail
	Err      error
}

func (m *MemoryEmailSender) Send(_ context.Context, to, subject, textBody, htmlBody string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return m.Err
	}
	m.messages = append(m.messages, SentEmail{
		To:       to,
		Subject:  subject,
		TextBody: textBody,
		HTMLBody: htmlBody,
		Code:     extractSixDigitCode(textBody),
	})
	return nil
}

func (m *MemoryEmailSender) Messages() []SentEmail {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]SentEmail, len(m.messages))
	copy(out, m.messages)
	return out
}

func (m *MemoryEmailSender) Last() (SentEmail, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.messages) == 0 {
		return SentEmail{}, false
	}
	return m.messages[len(m.messages)-1], true
}

func (m *MemoryEmailSender) LastFor(to string) (SentEmail, bool) {
	target := normalizeEmail(to)
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.messages) - 1; i >= 0; i-- {
		if normalizeEmail(m.messages[i].To) == target {
			return m.messages[i], true
		}
	}
	return SentEmail{}, false
}

func (m *MemoryEmailSender) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.messages = nil
}

func renderCodeEmail(purpose, code string) (subject, textBody, htmlBody string) {
	var heading, intro, footer string
	switch purpose {
	case PurposeRegisterVerify:
		subject = "Подтверждение регистрации в Relay"
		heading = "Подтвердите вашу почту"
		intro = "Используйте этот одноразовый код для завершения регистрации в Relay:"
		footer = "Если вы не регистрировались в Relay, просто проигнорируйте это письмо."
	case PurposeLoginVerify:
		subject = "Код подтверждения входа в Relay"
		heading = "Подтверждение входа"
		intro = "Введите этот одноразовый код для входа в аккаунт Relay:"
		footer = "Если это были не вы, немедленно смените пароль."
	case PurposePasswordReset:
		subject = "Сброс пароля в Relay"
		heading = "Сброс пароля"
		intro = "Используйте этот одноразовый код для установки нового пароля в Relay:"
		footer = "Если вы не запрашивали сброс пароля, проигнорируйте это письмо."
	default:
		subject = "Код подтверждения Relay"
		heading = "Код подтверждения"
		intro = "Ваш одноразовый код для Relay:"
		footer = "Если вы не запрашивали этот код, проигнорируйте письмо."
	}

	textBody = fmt.Sprintf(
		"%s\n\n%s\n\nКод: %s\n\nКод действует 15 минут. %s\n",
		heading, intro, code, footer,
	)
	htmlBody = fmt.Sprintf(
		`<!doctype html><html lang="ru"><body style="font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;color:#111827;line-height:1.5;padding:24px;">`+
			`<h2 style="margin:0 0 12px;">%s</h2>`+
			`<p style="margin:0 0 16px;">%s</p>`+
			`<div style="display:inline-block;padding:12px 20px;font-size:28px;font-weight:700;letter-spacing:6px;background:#f3f4f6;border-radius:8px;font-family:ui-monospace,SFMono-Regular,Menlo,monospace;">%s</div>`+
			`<p style="margin:16px 0 0;color:#4b5563;font-size:14px;">Код действует 15 минут. %s</p>`+
			`</body></html>`,
		html.EscapeString(heading),
		html.EscapeString(intro),
		html.EscapeString(code),
		html.EscapeString(footer),
	)
	return subject, textBody, htmlBody
}
