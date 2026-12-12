package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBrevoEmailSender(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		var gotMethod, gotAPIKey, gotContentType, gotAccept string
		var gotPayload brevoPayload

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotAPIKey = r.Header.Get("api-key")
			gotContentType = r.Header.Get("content-type")
			gotAccept = r.Header.Get("accept")
			if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
				t.Errorf("decode payload: %v", err)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"messageId":"<test@brevo>"}`)
		}))
		t.Cleanup(server.Close)

		sender := &BrevoEmailSender{
			APIKey:    "xkeysib-secret-test-key",
			FromEmail: "noreply@relayhost.online",
			FromName:  "Relay",
			Endpoint:  server.URL,
			Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		}
		err := sender.Send(context.Background(), "alice@example.com", "Код входа", "Код: 482910", "<p>482910</p>")
		if err != nil {
			t.Fatalf("Send failed: %v", err)
		}
		if gotMethod != http.MethodPost {
			t.Fatalf("method = %q, want POST", gotMethod)
		}
		if gotAPIKey != "xkeysib-secret-test-key" {
			t.Fatalf("api-key = %q, want secret key", gotAPIKey)
		}
		if gotContentType != "application/json" || gotAccept != "application/json" {
			t.Fatalf("unexpected headers content-type=%q accept=%q", gotContentType, gotAccept)
		}
		if gotPayload.Sender.Email != "noreply@relayhost.online" || gotPayload.Sender.Name != "Relay" {
			t.Fatalf("unexpected sender: %+v", gotPayload.Sender)
		}
		if len(gotPayload.To) != 1 || gotPayload.To[0].Email != "alice@example.com" {
			t.Fatalf("unexpected recipients: %+v", gotPayload.To)
		}
		if gotPayload.Subject != "Код входа" || gotPayload.TextContent != "Код: 482910" || gotPayload.HTMLContent != "<p>482910</p>" {
			t.Fatalf("unexpected body: %+v", gotPayload)
		}
	})

	t.Run("error_hides_api_key", func(t *testing.T) {
		secretKey := "xkeysib-never-log-this-secret"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"code":"unauthorized","message":"Key not found"}`)
		}))
		t.Cleanup(server.Close)

		var logBuf bytes.Buffer
		sender := &BrevoEmailSender{
			APIKey:    secretKey,
			FromEmail: "noreply@relayhost.online",
			FromName:  "Relay",
			Endpoint:  server.URL,
			Logger:    slog.New(slog.NewTextHandler(&logBuf, nil)),
		}
		err := sender.Send(context.Background(), "alice@example.com", "Test", "Код: 123456", "<p>123456</p>")
		if err == nil {
			t.Fatal("expected error for 401 response")
		}
		if strings.Contains(err.Error(), secretKey) {
			t.Fatalf("error leaked api key: %v", err)
		}
		logs := logBuf.String()
		if strings.Contains(logs, secretKey) {
			t.Fatalf("logs leaked api key: %s", logs)
		}
		if !strings.Contains(logs, "401") || !strings.Contains(logs, "Key not found") {
			t.Fatalf("expected status and brevo error body in logs, got: %s", logs)
		}
	})
}

func TestNewEmailSenderFromEnv(t *testing.T) {
	t.Run("default_console", func(t *testing.T) {
		t.Setenv("RELAY_MAIL_DRIVER", "")
		t.Setenv("RELAY_BREVO_API_KEY", "")
		t.Setenv("RELAY_MAIL_FROM_EMAIL", "")
		sender, err := NewEmailSenderFromEnv(nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if _, ok := sender.(*ConsoleEmailSender); !ok {
			t.Fatalf("expected *ConsoleEmailSender, got %T", sender)
		}
	})

	t.Run("brevo_missing_api_key", func(t *testing.T) {
		t.Setenv("RELAY_MAIL_DRIVER", "brevo")
		t.Setenv("RELAY_BREVO_API_KEY", "")
		t.Setenv("RELAY_MAIL_FROM_EMAIL", "noreply@relayhost.online")
		if _, err := NewEmailSenderFromEnv(nil); err == nil {
			t.Fatal("expected fail-fast error when RELAY_BREVO_API_KEY is missing")
		}
	})

	t.Run("brevo_missing_from_email", func(t *testing.T) {
		t.Setenv("RELAY_MAIL_DRIVER", "brevo")
		t.Setenv("RELAY_BREVO_API_KEY", "test-key")
		t.Setenv("RELAY_MAIL_FROM_EMAIL", "")
		if _, err := NewEmailSenderFromEnv(nil); err == nil {
			t.Fatal("expected fail-fast error when RELAY_MAIL_FROM_EMAIL is missing")
		}
	})

	t.Run("brevo_valid", func(t *testing.T) {
		t.Setenv("RELAY_MAIL_DRIVER", "brevo")
		t.Setenv("RELAY_BREVO_API_KEY", "test-key")
		t.Setenv("RELAY_MAIL_FROM_EMAIL", "noreply@relayhost.online")
		t.Setenv("RELAY_MAIL_FROM_NAME", "")
		sender, err := NewEmailSenderFromEnv(nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		brevo, ok := sender.(*BrevoEmailSender)
		if !ok {
			t.Fatalf("expected *BrevoEmailSender, got %T", sender)
		}
		if brevo.FromName != "Relay" || brevo.FromEmail != "noreply@relayhost.online" {
			t.Fatalf("unexpected brevo sender config: %+v", brevo)
		}
	})

	t.Run("unsupported_driver", func(t *testing.T) {
		t.Setenv("RELAY_MAIL_DRIVER", "smtp")
		if _, err := NewEmailSenderFromEnv(nil); err == nil {
			t.Fatal("expected error for unsupported driver")
		}
	})
}

func TestConsoleAndMemoryEmailSenders(t *testing.T) {
	var buf bytes.Buffer
	console := &ConsoleEmailSender{Out: &buf}
	subject, textBody, htmlBody := renderCodeEmail(PurposeRegisterVerify, "654321")
	if err := console.Send(context.Background(), "bob@example.com", subject, textBody, htmlBody); err != nil {
		t.Fatalf("console Send failed: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"bob@example.com", subject, "654321"} {
		if !strings.Contains(out, want) {
			t.Fatalf("console output missing %q: %s", want, out)
		}
	}

	mem := &MemoryEmailSender{}
	if err := mem.Send(context.Background(), "bob@example.com", subject, textBody, htmlBody); err != nil {
		t.Fatalf("memory Send failed: %v", err)
	}
	msg, ok := mem.LastFor("BOB@example.com")
	if !ok || msg.Code != "654321" || msg.To != "bob@example.com" {
		t.Fatalf("unexpected memory email: %+v ok=%v", msg, ok)
	}
}

func TestEmailUsernameAndCodeValidation(t *testing.T) {
	for _, valid := range []string{"alice@example.com", "user+tag@sub.relayhost.online"} {
		if !ValidEmail(valid) {
			t.Fatalf("expected valid email %q", valid)
		}
	}
	for _, invalid := range []string{"", "not-an-email", "a@localhost", "Name <a@example.com>", "a b@example.com"} {
		if ValidEmail(invalid) {
			t.Fatalf("expected invalid email %q", invalid)
		}
	}
	for _, valid := range []string{"Alice", "Иван", "demo-user"} {
		if !validUsername(valid) {
			t.Fatalf("expected valid username %q", valid)
		}
	}
	for _, invalid := range []string{"ab", "bad\nname", strings.Repeat("a", 33)} {
		if validUsername(invalid) {
			t.Fatalf("expected invalid username %q", invalid)
		}
	}
	code, digest, err := generateCode()
	if err != nil || !validCode(code) || digest != codeDigest(code) {
		t.Fatalf("unexpected generated code: %q err=%v", code, err)
	}
}
