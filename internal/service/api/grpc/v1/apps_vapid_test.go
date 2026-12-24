package v1

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"fmt"
	"log/slog"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/webitel/im-account-service/internal/model"
	"github.com/webitel/im-account-service/internal/store"
	impb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

func newVapidService(storage store.AppStore, subject *string) *ApplicationService {
	return NewApplicationService(storage, slog.Default(), WithWebPush(func() string { return *subject }))
}

func plaintextLeaked(t *testing.T, msg proto.Message, private []byte) bool {
	t.Helper()

	wire, err := proto.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, form := range [][]byte{
		private,
		[]byte(base64.RawURLEncoding.EncodeToString(private)),
		[]byte(base64.StdEncoding.EncodeToString(private)),
	} {
		if bytes.Contains(wire, form) {
			return true
		}
	}

	return false
}

func TestCreateApp_GeneratesVAPID(t *testing.T) {
	inputs := map[string]*impb.InputApp{
		"AC-S7-1 plain":      {Name: "a"},
		"AC-S7-1 web proxy":  {Name: "a", Service: &impb.AppService{PushService: &impb.PUSHServiceClient{Web: &impb.PushWebProxyClient{Proxy: "https://p.example.com"}}}},
		"AC-S7-1 fcm":        {Name: "a", Service: &impb.AppService{PushService: &impb.PUSHServiceClient{Fcm: &impb.PushFCMServiceClient{}}}},
		"AC-S7-1 empty push": {Name: "a", Service: &impb.AppService{PushService: &impb.PUSHServiceClient{}}},
	}

	for name, input := range inputs {
		t.Run(name, func(t *testing.T) {
			subject := "mailto:ops@example.com"
			fake := &fakeAppStore{}

			resp, err := newVapidService(fake, &subject).CreateApp(context.Background(), &impb.CreateAppRequest{App: input})
			if err != nil {
				t.Fatalf("CreateApp() error = %v", err)
			}

			stored := fake.last.Proto().GetService().GetPushService().GetWebPush()

			point, err := base64.RawURLEncoding.DecodeString(stored.GetPublicKey())
			if err != nil || len(point) != 65 || point[0] != 0x04 {
				t.Errorf("stored public_key = %q, want base64url of a 65-byte 0x04 point (err = %v)", stored.GetPublicKey(), err)
			}

			scalar, err := base64.RawURLEncoding.DecodeString(stored.GetPrivateKey())
			if err != nil || len(scalar) != 32 {
				t.Fatalf("AC-S12-1: handed private_key: want base64url of 32 bytes, len = %d, err = %v", len(scalar), err)
			}

			private, err := ecdh.P256().NewPrivateKey(scalar)
			if err != nil {
				t.Fatalf("AC-S7-2: private_key is not a P-256 scalar: %v", err)
			}

			if !bytes.Equal(private.PublicKey().Bytes(), point) {
				t.Error("AC-S7-2: private key does not match public_key")
			}

			if got := resp.GetService().GetPushService().GetWebPush().GetPrivateKey(); got != "" {
				t.Errorf("AC-S12-3: response private_key = %q, want empty", got)
			}

			if plaintextLeaked(t, resp, private.Bytes()) {
				t.Error("AC-S12-3: plaintext private key found in the response")
			}

			if stored.GetSubject() != "" {
				t.Errorf("AC-S7-6: stored subject = %q, want empty", stored.GetSubject())
			}

			if got := resp.GetService().GetPushService().GetWebPush().GetSubject(); got != subject {
				t.Errorf("AC-S7-6: response subject = %q, want %q", got, subject)
			}

			if got := resp.GetService().GetPushService().GetWebPush().GetPublicKey(); got != stored.GetPublicKey() {
				t.Errorf("response public_key = %q, want %q", got, stored.GetPublicKey())
			}
		})
	}
}

func TestCreateApp_WebPushInputRejected(t *testing.T) {
	subject := ""
	fake := &fakeAppStore{}

	_, err := newVapidService(fake, &subject).CreateApp(context.Background(), &impb.CreateAppRequest{
		App: &impb.InputApp{
			Name: "a",
			Service: &impb.AppService{PushService: &impb.PUSHServiceClient{
				WebPush: &impb.PushWebPushClient{Subject: "mailto:a@b.c"},
			}},
		},
	})

	if got := errorStatus(err); got != "BAD_APP_PUSH_SERVICE" {
		t.Errorf("AC-S7-4: status = %q, want BAD_APP_PUSH_SERVICE (err = %v)", got, err)
	}

	if fake.created != 0 {
		t.Errorf("AC-S7-4: store.Create called %d times, want 0", fake.created)
	}
}

func TestCreateApp_KeepsPushInput(t *testing.T) {
	subject := ""
	fake := &fakeAppStore{}
	push := &impb.PUSHServiceClient{
		Web: &impb.PushWebProxyClient{Proxy: "https://p.example.com", Token: []byte("t")},
		Fcm: &impb.PushFCMServiceClient{},
		Apn: &impb.PushAPNServiceClient{},
	}

	_, err := newVapidService(fake, &subject).CreateApp(context.Background(), &impb.CreateAppRequest{
		App: &impb.InputApp{Name: "a", Service: &impb.AppService{PushService: proto.Clone(push).(*impb.PUSHServiceClient)}},
	})
	if err != nil {
		t.Fatalf("CreateApp() error = %v", err)
	}

	got := proto.Clone(fake.last.Proto().GetService().GetPushService()).(*impb.PUSHServiceClient)
	got.WebPush = nil

	if !proto.Equal(got, push) {
		t.Errorf("AC-S7-5: stored push service = %v, want %v", got, push)
	}
}

func TestCreateApp_StoreEncodeFails(t *testing.T) {
	fake := &secretStore{createErr: fmt.Errorf("encode config: %w", store.ErrSecretCodec)}
	subject := ""

	_, err := NewApplicationService(fake, slog.Default(), WithWebPush(func() string { return subject })).
		CreateApp(context.Background(), &impb.CreateAppRequest{App: &impb.InputApp{Name: "a"}})

	if got := errorStatus(err); got != "VAPID_KEY_FAILED" {
		t.Errorf("AC-S12-6: status = %q, want VAPID_KEY_FAILED (err = %v)", got, err)
	}

	if code := status.Code(err); code != codes.Internal {
		t.Errorf("AC-S12-6: code = %v, want %v", code, codes.Internal)
	}

	if fake.stored != 0 {
		t.Errorf("AC-S12-6: %d rows stored, want 0", fake.stored)
	}
}

func TestSearchApps_StoreDecodeFails(t *testing.T) {
	fake := &secretStore{searchErr: fmt.Errorf("decode config: %w", store.ErrSecretCodec)}
	subject := ""

	resp, err := newVapidService(fake, &subject).SearchApps(context.Background(), &impb.SearchAppRequest{})
	if err == nil {
		t.Fatal("AC-S12-6: SearchApps() error = nil, want the decode error")
	}

	if resp != nil {
		t.Errorf("AC-S12-6: SearchApps() = %v, want no partial result", resp)
	}
}

func TestSearchApps_WebPushSubject(t *testing.T) {
	keyed := model.ProtoApplication(&impb.Application{
		Id: "keyed",
		Service: &impb.AppService{PushService: &impb.PUSHServiceClient{
			WebPush: &impb.PushWebPushClient{PublicKey: "pub", PrivateKey: "plain-secret", CreatedAt: 1},
		}},
	})
	keyless := model.ProtoApplication(&impb.Application{Id: "keyless"})

	subject := "mailto:ops@example.com"
	svc := newVapidService(&fakeAppStore{apps: []*model.Application{keyed, keyless}}, &subject)

	search := func() map[string]*impb.Application {
		resp, err := svc.SearchApps(context.Background(), &impb.SearchAppRequest{})
		if err != nil {
			t.Fatalf("SearchApps() error = %v", err)
		}

		byID := make(map[string]*impb.Application)
		for _, app := range resp.GetData() {
			byID[app.GetId()] = app
		}

		return byID
	}

	for _, want := range []string{"mailto:ops@example.com", "https://example.com", ""} {
		subject = want

		apps := search()
		if got := apps["keyed"].GetService().GetPushService().GetWebPush().GetSubject(); got != want {
			t.Errorf("AC-S7-6: subject = %q, want %q", got, want)
		}

		if apps["keyed"].GetService().GetPushService().GetWebPush().GetPublicKey() != "pub" {
			t.Error("AC-S7-6: public_key must be kept")
		}

		if got := apps["keyed"].GetService().GetPushService().GetWebPush().GetPrivateKey(); got != "" {
			t.Errorf("AC-S12-3: private_key = %q, want empty", got)
		}

		if got := apps["keyed"].GetService().GetPushService().GetWebPush().GetCreatedAt(); got != 1 {
			t.Errorf("AC-S12-3: created_at = %d, want 1", got)
		}

		if got := keyed.Proto().GetService().GetPushService().GetWebPush().GetPrivateKey(); got != "plain-secret" {
			t.Errorf("AC-S12-3: stored private_key = %q, want unchanged", got)
		}

		if apps["keyless"].GetService().GetPushService().GetWebPush() != nil {
			t.Error("AC-S7-6: app without keys must have no web_push")
		}

		if got := keyed.Proto().GetService().GetPushService().GetWebPush().GetSubject(); got != "" {
			t.Errorf("AC-S7-6: stored subject = %q, want empty", got)
		}
	}
}
