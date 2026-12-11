package model

import (
	"testing"

	v1 "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

func TestAppClients_IdentityLink(t *testing.T) {
	newApp := func(link *v1.IdentityLink) *Application {
		return ProtoApplication(&v1.Application{
			Dc: 1,
			Id: "app-1",
			Clients: &v1.AppClients{
				IDp:          map[string]string{"widget": "widget", "customer": "customer"},
				IdentityLink: link,
			},
		})
	}

	if newApp(nil).Clients().IdentityLink() != nil {
		t.Error("IdentityLink() must be nil when not configured")
	}

	if newApp(&v1.IdentityLink{Enabled: false, Issuers: []string{"widget"}}).Clients().IdentityLink() != nil {
		t.Error("IdentityLink() must be nil when disabled")
	}

	tests := []struct {
		name    string
		issuers []string
		iss     string
		want    bool
	}{
		{"any iDp issuer", nil, "widget", true},
		{"not an iDp issuer", nil, "unknown", false},
		{"empty issuer", nil, "", false},
		{"reserved webitel", nil, "webitel", false},
		{"reserved bot", []string{"bot"}, "bot", false},
		{"listed issuer", []string{"widget"}, "widget", true},
		{"not listed issuer", []string{"widget"}, "customer", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			scheme := newApp(&v1.IdentityLink{Enabled: true, Issuers: tc.issuers}).Clients().IdentityLink()
			if scheme == nil {
				t.Fatal("IdentityLink() = nil, want enabled")
			}

			if got := scheme.AllowIssuer(tc.iss); got != tc.want {
				t.Errorf("AllowIssuer(%q) = %v, want %v", tc.iss, got, tc.want)
			}
		})
	}
}
