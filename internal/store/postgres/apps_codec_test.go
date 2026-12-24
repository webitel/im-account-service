package postgres

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	cryptoschema "github.com/webitel/crypto/cryptostore/schema"

	"github.com/webitel/im-account-service/internal/crypto"
	"github.com/webitel/im-account-service/internal/store"
	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

// Test-only copy of the C6 unit until webitel-cryptoctl ships schema.IMAccount (D23a).
const imAccountSchema = `{"version":1,"units":{"im_account.app":{"fields":{"config":{"nested":[{"path":["service","push_service","web_push","private_key"]}]}}}}}`

func testCodec(t *testing.T, keyring string) *cryptoschema.Codec {
	t.Helper()

	base, err := crypto.FromKeyring(keyring)
	if err != nil {
		t.Fatalf("FromKeyring() error = %v", err)
	}

	codec, err := cryptoschema.NewCodec(
		cryptoschema.WithBase(base),
		cryptoschema.WithBaseline(cryptoschema.MustParseConfig(imAccountSchema)),
	)
	if err != nil {
		t.Fatalf("NewCodec() error = %v", err)
	}

	return codec
}

func newConfig(t *testing.T) (config []byte, private string) {
	t.Helper()

	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	private = base64.RawURLEncoding.EncodeToString(key.Bytes())
	app := &adminpb.Application{
		Id:      "app-1",
		Name:    "name",
		Captcha: &adminpb.AppCaptcha{Enabled: true, Secret: "captcha"},
		Service: &adminpb.AppService{
			Secret: "svc",
			PushService: &adminpb.PUSHServiceClient{
				Web: &adminpb.PushWebProxyClient{Proxy: "https://p.example.com"},
				WebPush: &adminpb.PushWebPushClient{
					PublicKey:  base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
					PrivateKey: private,
					CreatedAt:  42,
				},
			},
		},
	}

	config, err = protojsonCodec.Marshal(app)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}

	return config, private
}

func leaf(t *testing.T, config []byte) string {
	t.Helper()

	var doc map[string]any
	if err := json.Unmarshal(config, &doc); err != nil {
		t.Fatalf("config is not a JSON object: %v", err)
	}

	for _, key := range []string{"service", "push_service", "web_push"} {
		doc, _ = doc[key].(map[string]any)
	}

	value, _ := doc["private_key"].(string)

	return value
}

func TestEncodeConfig(t *testing.T) {
	codec := testCodec(t, "correct-horse-battery-staple!")
	config, private := newConfig(t)

	encoded, err := encodeConfig(context.Background(), codec, config)
	if err != nil {
		t.Fatalf("encodeConfig() error = %v", err)
	}

	t.Run("AC-S12-1 leaf is a cbox frame of the JSON scalar", func(t *testing.T) {
		frame := leaf(t, encoded)
		if !strings.HasPrefix(frame, "cbox:") {
			t.Fatalf("private_key = %q, want cbox: prefix", frame)
		}

		plain, encrypted, err := codec.Base().DecryptText(context.Background(), frame)
		if err != nil || !encrypted {
			t.Fatalf("DecryptText() encrypted = %v, error = %v", encrypted, err)
		}

		want, _ := json.Marshal(private)
		if string(plain) != string(want) {
			t.Errorf("opened frame = %s, want %s", plain, want)
		}
	})

	t.Run("AC-S12-3 row holds no plaintext", func(t *testing.T) {
		if strings.Contains(string(encoded), private) {
			t.Error("encoded config contains the plaintext private key")
		}
	})

	t.Run("AC-S12-1 other fields unchanged", func(t *testing.T) {
		var got, want adminpb.Application

		opts := protojson.UnmarshalOptions{DiscardUnknown: true}
		if err := opts.Unmarshal(encoded, &got); err != nil {
			t.Fatalf("unmarshal encoded: %v", err)
		}

		if err := opts.Unmarshal(config, &want); err != nil {
			t.Fatalf("unmarshal source: %v", err)
		}

		got.Service.PushService.WebPush.PrivateKey = ""
		want.Service.PushService.WebPush.PrivateKey = ""

		if !proto.Equal(&got, &want) {
			t.Errorf("config = %v, want %v", &got, &want)
		}
	})
}

func TestEncodeConfig_WithoutKeys(t *testing.T) {
	codec := testCodec(t, "correct-horse-battery-staple!")
	config := []byte(`{"id":"app-1","name":"n","service":{"push_service":{"web":{"proxy":"https://p.example.com"}}}}`)

	encoded, err := encodeConfig(context.Background(), codec, config)
	if err != nil {
		t.Fatalf("encodeConfig() error = %v", err)
	}

	if !jsonEqual(t, encoded, config) {
		t.Errorf("config = %s, want unchanged %s", encoded, config)
	}
}

func TestDecodeConfig(t *testing.T) {
	codec := testCodec(t, "correct-horse-battery-staple!")
	config, private := newConfig(t)

	encoded, err := encodeConfig(context.Background(), codec, config)
	if err != nil {
		t.Fatalf("encodeConfig() error = %v", err)
	}

	decoded, err := decodeConfig(context.Background(), codec, encoded)
	if err != nil {
		t.Fatalf("decodeConfig() error = %v", err)
	}

	var app adminpb.Application
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(decoded, &app); err != nil {
		t.Fatalf("unmarshal decoded: %v", err)
	}

	web := app.GetService().GetPushService().GetWebPush()
	if web.GetPrivateKey() != private {
		t.Errorf("AC-S12-2: private_key = %q, want %q", web.GetPrivateKey(), private)
	}

	raw, err := base64.RawURLEncoding.DecodeString(web.GetPrivateKey())
	if err != nil || len(raw) != 32 {
		t.Fatalf("AC-S12-2: private_key: len = %d, err = %v", len(raw), err)
	}

	key, err := ecdh.P256().NewPrivateKey(raw)
	if err != nil {
		t.Fatalf("AC-S12-2: not a P-256 scalar: %v", err)
	}

	if got := base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()); got != web.GetPublicKey() {
		t.Errorf("AC-S12-2: derived public key = %q, want %q", got, web.GetPublicKey())
	}
}

func TestCodecRotation(t *testing.T) {
	ctx := context.Background()
	config, private := newConfig(t)

	oldOnly := testCodec(t, "[1]old-keyring-material-0001")
	both := testCodec(t, "[1]old-keyring-material-0001,[2]new-keyring-material-0002")
	newOnly := testCodec(t, "[2]new-keyring-material-0002")

	stored, err := encodeConfig(ctx, oldOnly, config)
	if err != nil {
		t.Fatalf("encodeConfig(old) error = %v", err)
	}

	decoded, err := decodeConfig(ctx, both, stored)
	if err != nil {
		t.Fatalf("decodeConfig(both) error = %v", err)
	}

	rotated, err := encodeConfig(ctx, both, decoded)
	if err != nil {
		t.Fatalf("encodeConfig(both) error = %v", err)
	}

	got, err := decodeConfig(ctx, newOnly, rotated)
	if err != nil {
		t.Fatalf("AC-S12-4: decodeConfig(new only) error = %v", err)
	}

	if !strings.Contains(string(got), private) {
		t.Error("AC-S12-4: plaintext private key lost after rotation")
	}
}

func TestDecodeConfig_Failure(t *testing.T) {
	ctx := context.Background()
	config, private := newConfig(t)

	stored, err := encodeConfig(ctx, testCodec(t, "[1]old-keyring-material-0001"), config)
	if err != nil {
		t.Fatalf("encodeConfig() error = %v", err)
	}

	got, err := decodeConfig(ctx, testCodec(t, "[2]other-keyring-material-02"), stored)
	if !errors.Is(err, store.ErrSecretCodec) {
		t.Errorf("AC-S12-6: decodeConfig() error = %v, want store.ErrSecretCodec", err)
	}

	if strings.Contains(string(got), private) {
		t.Error("AC-S12-6: partial plaintext returned on failure")
	}
}

func TestEncodeConfig_Failure(t *testing.T) {
	codec := testCodec(t, "correct-horse-battery-staple!")

	got, err := encodeConfig(context.Background(), codec, []byte(`{"service":`))
	if !errors.Is(err, store.ErrSecretCodec) {
		t.Errorf("AC-S12-6: encodeConfig() error = %v, want store.ErrSecretCodec", err)
	}

	if got != nil {
		t.Errorf("AC-S12-6: encodeConfig() = %s, want nil", got)
	}
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()

	var left, right any
	if err := json.Unmarshal(a, &left); err != nil {
		t.Fatalf("unmarshal %s: %v", a, err)
	}

	if err := json.Unmarshal(b, &right); err != nil {
		t.Fatalf("unmarshal %s: %v", b, err)
	}

	l, _ := json.Marshal(left)
	r, _ := json.Marshal(right)

	return string(l) == string(r)
}
