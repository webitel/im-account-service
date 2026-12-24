package v1

import (
	"context"
	"testing"

	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
	v1 "github.com/webitel/im-account-service/proto/gen/im/service/auth/v1"
)

func proxyPush(token string) *v1.PUSHSubscription {
	return &v1.PUSHSubscription{Token: &v1.PUSHSubscription_WebProxyToken{WebProxyToken: token}}
}

func TestRegisterDevice_WebProxyValidation(t *testing.T) {
	tests := []struct {
		name   string
		req    *v1.RegisterDeviceRequest
		status string
	}{
		{"AC-S2-1 empty proxy token", &v1.RegisterDeviceRequest{Push: proxyPush("")}, "TOKEN_REQUIRED"},
		{"AC-S2-4 voip proxy token", &v1.RegisterDeviceRequest{Voip: proxyPush("x")}, "VOIP_TOKEN_INVALID"},
		{
			"AC-S2-4 voip web unchanged",
			&v1.RegisterDeviceRequest{Voip: &v1.PUSHSubscription{Token: &v1.PUSHSubscription_Web{Web: &v1.WebPushSubscription{Endpoint: "https://e"}}}},
			"VOIP_TOKEN_INVALID",
		},
	}
	api := &AccountService{}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := api.RegisterDevice(context.Background(), tc.req)
			if got := errorStatus(err); got != tc.status {
				t.Errorf("RegisterDevice() status = %q, want %q (err = %v)", got, tc.status, err)
			}
		})
	}
}

func TestCheckPushServiceClient_WebProxy(t *testing.T) {
	tests := []struct {
		name   string
		client *adminpb.PUSHServiceClient
		status string
	}{
		{"AC-S2-2 no push service", &adminpb.PUSHServiceClient{}, "NO_WEB_PROXY_SERVICE"},
		{"AC-S2-2 web without proxy", &adminpb.PUSHServiceClient{Web: &adminpb.PushWebProxyClient{}}, "NO_WEB_PROXY_SERVICE"},
		{"AC-S2-2 nil client", nil, "NO_WEB_PROXY_SERVICE"},
		{"AC-S2-3 with proxy", &adminpb.PUSHServiceClient{Web: &adminpb.PushWebProxyClient{Proxy: "https://p.example.com"}}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := checkPushServiceClient(tc.client, proxyPush("tok"))
			if got := errorStatus(err); got != tc.status {
				t.Errorf("checkPushServiceClient() status = %q, want %q (err = %v)", got, tc.status, err)
			}
		})
	}
}

func TestIsValidPushToken_WebProxy(t *testing.T) {
	if !isValidPushToken(proxyPush("tok")) {
		t.Error("isValidPushToken(proxy tok) = false, want true")
	}

	if isValidPushToken(proxyPush("")) {
		t.Error("isValidPushToken(proxy empty) = true, want false")
	}
}
