package v1

import (
	"strings"
	"testing"

	"github.com/webitel/im-account-service/internal/store"
	voippb "github.com/webitel/im-account-service/proto/gen/im/service/voip/v1"
)

// TestInputPeer checks the [from] presence only ; the format is validated by the store.
func TestInputPeer(t *testing.T) {
	for _, tc := range []struct {
		name string
		from *voippb.InputPeer
		want store.InputPeer
		fail bool // (400) Bad Request
	}{
		{"unset", nil, nil, false},
		{"empty", &voippb.InputPeer{}, nil, false},
		{"session", &voippb.InputPeer{Kind: &voippb.InputPeer_SessionId{SessionId: " sid "}}, store.InputPeerSessionId("sid"), false},
		{"session as is", &voippb.InputPeer{Kind: &voippb.InputPeer_SessionId{SessionId: "not-a-uuid"}}, store.InputPeerSessionId("not-a-uuid"), false},
		{"session empty", &voippb.InputPeer{Kind: &voippb.InputPeer_SessionId{}}, nil, true},
		{"session blank", &voippb.InputPeer{Kind: &voippb.InputPeer_SessionId{SessionId: "  "}}, nil, true},
		{"contact", &voippb.InputPeer{Kind: &voippb.InputPeer_Id{Id: " cid "}}, store.InputPeerContactId("cid"), false},
		{"contact empty", &voippb.InputPeer{Kind: &voippb.InputPeer_Id{}}, nil, true},
		{"user", &voippb.InputPeer{Kind: &voippb.InputPeer_User{User: &voippb.InputUser{Id: " uid ", App: " app "}}}, store.InputPeerUser{Id: "uid", App: "app"}, false},
		{"user nil", &voippb.InputPeer{Kind: &voippb.InputPeer_User{}}, nil, true},
		{"user empty", &voippb.InputPeer{Kind: &voippb.InputPeer_User{User: &voippb.InputUser{App: "app"}}}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var raw string
			if tc.from != nil {
				raw = tc.from.String()
			}
			got, err := inputPeer("to", tc.from) // any field ; NOT [from] only
			if err != nil && !strings.Contains(err.Error(), "voip: to.") {
				t.Errorf("err = %v ; want the field path", err)
			}
			if (err != nil) != tc.fail {
				t.Fatalf("err = %v, want fail %v", err, tc.fail)
			}
			if !tc.fail && got != tc.want {
				t.Errorf("from = %#v, want %#v", got, tc.want)
			}
			if tc.from != nil && tc.from.String() != raw {
				t.Errorf("request modified: %s ; was %s", tc.from.String(), raw)
			}
		})
	}
}
