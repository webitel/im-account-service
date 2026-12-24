package v1

import (
	"bytes"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/webitel/im-account-service/internal/model"
	impb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

func TestGetWebPushSecret_UnreadableKey(t *testing.T) {
	app := keyedApp("app-1").Proto()
	app.GetService().GetPushService().GetWebPush().PrivateKey = ""

	subject := ""
	fake := &secretStore{apps: []*model.Application{model.ProtoApplication(app)}}

	var logs bytes.Buffer

	resp, err := newSecretService(fake, &subject, &logs).
		GetWebPushSecret(peerContext(verifiedPeer("im-delivery-service")), &impb.GetWebPushSecretRequest{AppId: "app-1"})

	if resp != nil || status.Code(err) != codes.Internal || errorStatus(err) != "VAPID_KEY_FAILED" {
		t.Errorf("AC-S12-6: GetWebPushSecret() = %v, %v, want Internal VAPID_KEY_FAILED", resp, err)
	}
}
