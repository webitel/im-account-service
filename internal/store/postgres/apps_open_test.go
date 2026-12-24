package postgres

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/webitel/im-account-service/internal/store"
	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

func parseApp(t *testing.T, config []byte) *adminpb.Application {
	t.Helper()

	app := &adminpb.Application{}
	if err := protojsonCodec.Unmarshal(config, app); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}

	return app
}

func TestOpenConfig(t *testing.T) {
	ctx := context.Background()
	config, _ := newConfig(t)
	sealer := testCodec(t, "[1]old-keyring-material-0001")

	stored, err := encodeConfig(ctx, sealer, config)
	if err != nil {
		t.Fatalf("encodeConfig() error = %v", err)
	}

	want := parseApp(t, config)
	keyless := parseApp(t, config)
	keyless.GetService().GetPushService().GetWebPush().PrivateKey = ""

	tests := []struct {
		name    string
		keyring string
		want    *adminpb.Application
		logged  bool
	}{
		{"readable key is kept", "[1]old-keyring-material-0001", want, false},
		{"AC-S12-6 unreadable key is dropped", "[2]other-keyring-material-02", keyless, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer

			apps := NewAppStore(nil, testCodec(t, tc.keyring), slog.New(slog.NewTextHandler(&logs, nil)))

			got, err := apps.openConfig(ctx, "app-1", stored)
			if err != nil {
				t.Fatalf("openConfig() error = %v", err)
			}

			if app := parseApp(t, got); !proto.Equal(app, tc.want) {
				t.Errorf("openConfig() = %v, want %v", app, tc.want)
			}

			logged := strings.Contains(logs.String(), "level=ERROR") && strings.Contains(logs.String(), "app_id=app-1")
			if logged != tc.logged {
				t.Errorf("error logged = %v, want %v; logs: %s", logged, tc.logged, logs.String())
			}
		})
	}
}

func TestOpenConfig_InvalidJSON(t *testing.T) {
	apps := NewAppStore(nil, testCodec(t, "correct-horse-battery-staple!"), slog.New(slog.DiscardHandler))

	if _, err := apps.openConfig(context.Background(), "app-1", []byte(`{"service":`)); !errors.Is(err, store.ErrSecretCodec) {
		t.Errorf("openConfig() error = %v, want store.ErrSecretCodec", err)
	}
}
