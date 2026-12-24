package grpcx

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	impb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

func TestDataLogString_RedactsPrivateKey(t *testing.T) {
	const secret = "plain-secret-key"

	key := &impb.PushWebPushClient{PublicKey: "pub", PrivateKey: secret}
	app := &impb.Application{Service: &impb.AppService{PushService: &impb.PUSHServiceClient{WebPush: key}}}

	tests := []struct {
		name string
		msg  proto.Message
	}{
		{"nested message", &impb.GetWebPushSecretResponse{WebPush: key}},
		{"list item", &impb.ApplicationList{Data: []*impb.Application{app}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			text := dataLogString(tc.msg, newHandlerOptions(nil).Codec)

			if strings.Contains(text, secret) {
				t.Errorf("AC-S13-2: the private key appears in the dump: %s", text)
			}

			if !strings.Contains(text, redactedText) || !strings.Contains(text, "'pub'") {
				t.Errorf("dump = %s, want the redacted key next to the public one", text)
			}

			if key.GetPrivateKey() != secret {
				t.Error("the logged message itself was modified")
			}
		})
	}
}
