package v1

import (
	"bytes"
	"testing"

	"github.com/webitel/im-account-service/internal/model"
	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
	v1 "github.com/webitel/im-account-service/proto/gen/im/service/auth/v1"
)

func webPush(endpoint string, point, secret []byte) *v1.PUSHSubscription {
	return &v1.PUSHSubscription{Token: &v1.PUSHSubscription_Web{Web: &v1.WebPushSubscription{
		Endpoint: endpoint,
		Key:      &v1.WebPushSubscription_Key{P256Dh: point, Auth: secret},
	}}}
}

func validPoint() []byte { return append([]byte{0x04}, bytes.Repeat([]byte{1}, 64)...) }

func validSecret() []byte { return bytes.Repeat([]byte{2}, 16) }

func keyedClient(subject string) *adminpb.PUSHServiceClient {
	return &adminpb.PUSHServiceClient{WebPush: &adminpb.PushWebPushClient{PublicKey: "pub", Subject: subject}}
}

func TestCheckPushServiceClient_WebSubscription(t *testing.T) {
	badPoint := validPoint()
	badPoint[0] = 0x02

	tests := []struct {
		name   string
		client *adminpb.PUSHServiceClient
		sub    *v1.PUSHSubscription
		status string
	}{
		{"AC-S8-3 valid with key", keyedClient("mailto:a@b.c"), webPush("https://push.example.com/x", validPoint(), validSecret()), ""},
		{"AC-S8-3 valid with key, no subject", keyedClient(""), webPush("https://push.example.com/x", validPoint(), validSecret()), ""},
		{"AC-S8-3 no key", &adminpb.PUSHServiceClient{}, webPush("https://push.example.com/x", validPoint(), validSecret()), "NO_WEB_PUSH_SERVICE"},
		{"AC-S8-3 nil client", nil, webPush("https://push.example.com/x", validPoint(), validSecret()), "NO_WEB_PUSH_SERVICE"},
		{
			"AC-S8-3 key without public key",
			&adminpb.PUSHServiceClient{WebPush: &adminpb.PushWebPushClient{Subject: "mailto:a@b.c"}},
			webPush("https://push.example.com/x", validPoint(), validSecret()),
			"NO_WEB_PUSH_SERVICE",
		},
		{"AC-S8-1 http endpoint", keyedClient(""), webPush("http://push.example.com/x", validPoint(), validSecret()), "WEB_SUBSCRIPTION_INVALID"},
		{"AC-S8-1 relative endpoint", keyedClient(""), webPush("/x", validPoint(), validSecret()), "WEB_SUBSCRIPTION_INVALID"},
		{"AC-S8-1 no host", keyedClient(""), webPush("https:///x", validPoint(), validSecret()), "WEB_SUBSCRIPTION_INVALID"},
		{"AC-S8-2 p256dh short", keyedClient(""), webPush("https://p.example.com", validPoint()[:64], validSecret()), "WEB_SUBSCRIPTION_INVALID"},
		{"AC-S8-2 p256dh prefix", keyedClient(""), webPush("https://p.example.com", badPoint, validSecret()), "WEB_SUBSCRIPTION_INVALID"},
		{"AC-S8-2 p256dh missing", keyedClient(""), webPush("https://p.example.com", nil, validSecret()), "WEB_SUBSCRIPTION_INVALID"},
		{"AC-S8-2 auth short", keyedClient(""), webPush("https://p.example.com", validPoint(), validSecret()[:15]), "WEB_SUBSCRIPTION_INVALID"},
		{"AC-S8-2 auth long", keyedClient(""), webPush("https://p.example.com", validPoint(), append(validSecret(), 0)), "WEB_SUBSCRIPTION_INVALID"},
		{
			"AC-S8-2 key missing",
			keyedClient(""),
			&v1.PUSHSubscription{Token: &v1.PUSHSubscription_Web{Web: &v1.WebPushSubscription{Endpoint: "https://p.example.com"}}},
			"WEB_SUBSCRIPTION_INVALID",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := checkPushServiceClient(tc.client, tc.sub)
			if got := errorStatus(err); got != tc.status {
				t.Errorf("checkPushServiceClient() status = %q, want %q (err = %v)", got, tc.status, err)
			}
		})
	}
}

func TestWebPushKey(t *testing.T) {
	keyed := model.ProtoApplication(&adminpb.Application{
		Service: &adminpb.AppService{PushService: &adminpb.PUSHServiceClient{
			WebPush: &adminpb.PushWebPushClient{PublicKey: "pub", PrivateKey: "cbox:x"},
		}},
	})
	keyless := model.ProtoApplication(&adminpb.Application{})

	t.Run("AC-S8-4 app with key", func(t *testing.T) {
		resp, err := webPushKey(keyed)
		if err != nil {
			t.Fatalf("webPushKey() error = %v", err)
		}

		if resp.GetPublicKey() != "pub" {
			t.Errorf("public_key = %q, want pub", resp.GetPublicKey())
		}
	})

	for name, app := range map[string]*model.Application{"app without keys": keyless, "no app": nil} {
		t.Run("AC-S8-4 "+name, func(t *testing.T) {
			_, err := webPushKey(app)
			if got := errorStatus(err); got != "NO_WEB_PUSH_KEY" {
				t.Errorf("webPushKey() status = %q, want NO_WEB_PUSH_KEY (err = %v)", got, err)
			}
		})
	}
}
