package config_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/webitel/im-account-service/config"
)

func loadWithSubject(t *testing.T, subject string) (*config.Config, error) {
	t.Helper()

	startAsSystemdUnit(t, map[string]string{
		"postgres.dsn":     "postgres://db.example.com/im_test",
		"pubsub.url":       "amqp://mq.example.com/",
		"service.conn.key": "test-only-key",
	})
	t.Setenv("SERVICE_CONN_CA", "/etc/test/ca.crt")
	t.Setenv("SERVICE_CONN_CERT", "/etc/test/service.crt")
	t.Setenv("PUSH_WEB_SUBJECT", subject)

	return config.LoadServerConfig()
}

func TestLoadServerConfig_PushWebSubject(t *testing.T) {
	tests := []struct {
		name    string
		subject string
		valid   bool
	}{
		{"AC-S6-3 mailto", "mailto:ops@example.com", true},
		{"AC-S6-3 https", "https://example.com", true},
		{"AC-S6-3 bare email", "ops@example.com", false},
		{"AC-S6-3 http", "http://example.com", false},
		{"AC-S6-3 empty mailto", "mailto:", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadWithSubject(t, tc.subject)
			if !tc.valid {
				if err == nil || !strings.Contains(err.Error(), "push.web.subject") {
					t.Fatalf("LoadServerConfig() error = %v, want one naming push.web.subject", err)
				}

				return
			}

			if err != nil {
				t.Fatalf("LoadServerConfig() error = %v", err)
			}

			if cfg.Push.Web.Subject != tc.subject {
				t.Errorf("push.web.subject = %q, want %q", cfg.Push.Web.Subject, tc.subject)
			}
		})
	}
}

func TestLoadServerConfig_PushWebSubjectEmpty(t *testing.T) {
	var logs bytes.Buffer

	previous := slog.Default()

	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))

	t.Cleanup(func() { slog.SetDefault(previous) })

	cfg, err := loadWithSubject(t, "")
	if err != nil {
		t.Fatalf("AC-S6-4: LoadServerConfig() error = %v", err)
	}

	if cfg.Push.Web.Subject != "" {
		t.Errorf("push.web.subject = %q, want empty", cfg.Push.Web.Subject)
	}

	var warnings int

	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "level=WARN") && strings.Contains(line, "push.web.subject") {
			warnings++
		}
	}

	if warnings != 1 {
		t.Errorf("AC-S6-4: got %d push.web.subject warnings, want 1; logs:\n%s", warnings, logs.String())
	}
}
