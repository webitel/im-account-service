package model

import (
	"testing"

	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

func TestValidateAppPushServiceQuery(t *testing.T) {
	for _, proxy := range []string{"https://p/push?k=1", "https://p/push#f", "https://p/push?"} {
		push := &adminpb.PUSHServiceClient{Web: &adminpb.PushWebProxyClient{Proxy: proxy}}
		if err := ValidateAppPushService(push); err == nil {
			t.Errorf("%s: want error", proxy)
		}
	}
}
