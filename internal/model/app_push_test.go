package model

import (
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/webitel/im-account-service/internal/errors"
	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

func TestValidateAppPushService(t *testing.T) {
	web := func(proxy string) *adminpb.PUSHServiceClient {
		return &adminpb.PUSHServiceClient{Web: &adminpb.PushWebProxyClient{Proxy: proxy}}
	}

	tests := []struct {
		name  string
		input *adminpb.PUSHServiceClient
		valid bool
	}{
		{"nil", nil, true},
		{"empty proxy", web(""), true},
		{"https", web("https://push.example.com/web"), true},
		{"http", web("http://push.example.com/web"), true},
		{"ftp", web("ftp://h"), false},
		{"not a url", web("not a url"), false},
		{"relative", web("/rel"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateAppPushService(tc.input)
			if tc.valid {
				if err != nil {
					t.Fatalf("ValidateAppPushService() = %v, want nil", err)
				}

				return
			}

			e, _ := errors.FromError(err)
			if e == nil || e.Status != "BAD_APP_PUSH_SERVICE" || status.Code(err) != codes.InvalidArgument {
				t.Errorf("ValidateAppPushService() = %v, want BadRequest BAD_APP_PUSH_SERVICE", err)
			}
		})
	}
}

func TestValidateInputApp_PushService(t *testing.T) {
	input := &adminpb.InputApp{Service: &adminpb.AppService{
		PushService: &adminpb.PUSHServiceClient{Web: &adminpb.PushWebProxyClient{Proxy: "ftp://h"}},
	}}
	if code := status.Code(ValidateInputApp(input)); code != codes.InvalidArgument {
		t.Errorf("ValidateInputApp(bad web.proxy) code = %v, want %v", code, codes.InvalidArgument)
	}
}
