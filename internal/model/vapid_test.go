package model

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	imerr "github.com/webitel/im-account-service/internal/errors"
	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

type fakeEncrypter struct{ err error }

func (f fakeEncrypter) EncryptText(_ context.Context, data []byte) (string, error) {
	if f.err != nil {
		return "", f.err
	}

	return "cbox:" + base64.RawURLEncoding.EncodeToString(data), nil
}

func decryptFake(t *testing.T, text string) []byte {
	t.Helper()

	raw, ok := strings.CutPrefix(text, "cbox:")
	if !ok {
		t.Fatalf("private_key = %q, want cbox: prefix", text)
	}

	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		t.Fatalf("decode private_key: %v", err)
	}

	return data
}

func TestGenerateVAPID(t *testing.T) {
	before := time.Now()

	got, err := GenerateVAPID(context.Background(), fakeEncrypter{})
	if err != nil {
		t.Fatalf("GenerateVAPID() error = %v", err)
	}

	t.Run("AC-S7-1 public key format", func(t *testing.T) {
		point, err := base64.RawURLEncoding.DecodeString(got.GetPublicKey())
		if err != nil {
			t.Fatalf("public_key is not base64url without padding: %v", err)
		}

		if len(point) != 65 || point[0] != 0x04 {
			t.Errorf("public_key: len = %d, first byte = %#x, want 65 bytes starting 0x04", len(point), point[:1])
		}
	})

	t.Run("AC-S7-1 created_at", func(t *testing.T) {
		created := time.UnixMilli(got.GetCreatedAt())
		if created.Before(before.Add(-5*time.Second)) || created.After(time.Now().Add(5*time.Second)) {
			t.Errorf("created_at = %v, want within 5s of %v", created, before)
		}
	})

	t.Run("AC-S7-2 private key matches public key", func(t *testing.T) {
		private, err := ecdh.P256().NewPrivateKey(decryptFake(t, got.GetPrivateKey()))
		if err != nil {
			t.Fatalf("private_key is not a P-256 scalar: %v", err)
		}

		want := base64.RawURLEncoding.EncodeToString(private.PublicKey().Bytes())
		if got.GetPublicKey() != want {
			t.Errorf("public_key = %q, want derived %q", got.GetPublicKey(), want)
		}
	})

	t.Run("subject is not generated", func(t *testing.T) {
		if got.GetSubject() != "" {
			t.Errorf("subject = %q, want empty", got.GetSubject())
		}
	})
}

func TestGenerateVAPID_Unique(t *testing.T) {
	first, err1 := GenerateVAPID(context.Background(), fakeEncrypter{})
	second, err2 := GenerateVAPID(context.Background(), fakeEncrypter{})

	if err1 != nil || err2 != nil {
		t.Fatalf("GenerateVAPID() errors = %v, %v", err1, err2)
	}

	if first.GetPublicKey() == second.GetPublicKey() {
		t.Error("two generated key pairs share a public key")
	}
}

func TestGenerateVAPID_EncryptFails(t *testing.T) {
	_, err := GenerateVAPID(context.Background(), fakeEncrypter{err: errors.New("no keyring")})
	if err == nil {
		t.Error("GenerateVAPID() error = nil, want the encrypter error")
	}
}

func TestValidateInputApp_WebPushRejected(t *testing.T) {
	tests := []struct {
		name string
		push *adminpb.PushWebPushClient
	}{
		{"AC-S7-4 public key", &adminpb.PushWebPushClient{PublicKey: "k"}},
		{"AC-S7-4 private key", &adminpb.PushWebPushClient{PrivateKey: "cbox:x"}},
		{"AC-S7-4 created at", &adminpb.PushWebPushClient{CreatedAt: 1}},
		{"AC-S7-4 subject", &adminpb.PushWebPushClient{Subject: "mailto:a@b.c"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := &adminpb.InputApp{
				Name:    "a",
				Service: &adminpb.AppService{PushService: &adminpb.PUSHServiceClient{WebPush: tc.push}},
			}

			err := ValidateInputApp(input)
			if got := statusOf(err); got != "BAD_APP_PUSH_SERVICE" {
				t.Errorf("ValidateInputApp() status = %q, want BAD_APP_PUSH_SERVICE (err = %v)", got, err)
			}
		})
	}
}

func TestValidateInputApp_PushUnchanged(t *testing.T) {
	input := &adminpb.InputApp{
		Name: "a",
		Service: &adminpb.AppService{PushService: &adminpb.PUSHServiceClient{
			Web: &adminpb.PushWebProxyClient{Proxy: "https://p.example.com"},
			Fcm: &adminpb.PushFCMServiceClient{},
		}},
	}
	before := proto.Clone(input)

	if err := ValidateInputApp(input); err != nil {
		t.Fatalf("AC-S7-5: ValidateInputApp() error = %v", err)
	}

	if !proto.Equal(input, before) {
		t.Error("AC-S7-5: ValidateInputApp() mutated the input")
	}
}

func statusOf(err error) string {
	if e, ok := imerr.FromError(err); ok && e != nil {
		return e.Status
	}

	return ""
}
