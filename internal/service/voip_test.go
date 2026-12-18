package service

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/webitel/im-account-service/config"
	"github.com/webitel/im-account-service/internal/errors"
	"github.com/webitel/im-account-service/internal/model"
	"github.com/webitel/im-account-service/internal/store"
	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

func TestVoipServiceFromConfig(t *testing.T) {
	got := voipServiceFromConfig(&config.VoipConfig{
		Proxy:      []string{" sip:sip.example.org:5061;transport=tls;lr ", ""},
		WsURI:      "wss://sip.example.org/ws",
		Video:      true,
		STUN:       []string{"stun:stun.example.org"},
		TURN:       []string{"turn:turn.example.org"},
		TURNSecret: "s",
		TURNTTL:    time.Hour,
		SRTP:       "Optional",
		SRTPKeying: []string{"dtls", "sdes"},
		Codecs:     []string{"opus"},
	})
	want := &adminpb.VoipService{
		Proxy: []string{"sip:sip.example.org:5061;transport=tls;lr"},
		WsUri: "wss://sip.example.org/ws",
		Video: wrapperspb.Bool(true),
		IceServers: []*adminpb.VoipIceServer{
			{Urls: []string{"stun:stun.example.org"}},
			{
				Urls:        []string{"turn:turn.example.org"},
				Credentials: &adminpb.VoipIceServer_Secret{Secret: []byte("s")},
				Ttl:         3600,
			},
		},
		Media: &adminpb.VoipMediaConfig{
			Srtp: adminpb.VoipSRTPMode_VOIP_SRTP_MODE_OPTIONAL,
			Keying: []adminpb.VoipSRTPKeying{
				adminpb.VoipSRTPKeying_VOIP_SRTP_KEYING_DTLS,
				adminpb.VoipSRTPKeying_VOIP_SRTP_KEYING_SDES,
			},
			Codecs: []string{"opus"},
		},
	}
	if !proto.Equal(got.VoipService, want) {
		t.Errorf("voipServiceFromConfig() =\n%v\nwant\n%v", got.VoipService, want)
	}

	empty := voipServiceFromConfig(&config.VoipConfig{})
	if empty.GetMedia() != nil || len(empty.GetIceServers()) != 0 {
		t.Errorf("voipServiceFromConfig(empty) = %v", empty.VoipService)
	}
}

func TestHasScope(t *testing.T) {
	if !model.HasScope([]string{"chat", "voip"}, "voip") {
		t.Error("HasScope(voip) = false")
	}
	// case-sensitive, no trimming (RFC 6749 §3.3)
	for _, scope := range [][]string{nil, {"chat"}, {"VoIP"}, {" voip "}} {
		if model.HasScope(scope, "voip") {
			t.Errorf("HasScope(%q, voip) = true", scope)
		}
	}
}

type fakeDomains struct{ name string }

func (f fakeDomains) GetDomainName(context.Context, int64) (string, error) { return f.name, nil }

type fakeSessions struct {
	store.SessionStore // panics, if anything else is called
	saved              []model.Authorization
}

func (f *fakeSessions) SetVoipCredentials(_ context.Context, session *model.Authorization) error {
	if session.Id == "" {
		session.Id = "created-session-id" // JWT ; persisted
	}
	f.saved = append(f.saved, *session)
	return nil
}

func TestGetVoipAccount(t *testing.T) {
	now := time.Unix(1700000000, 0)
	ttl := 48 * time.Hour
	contact := &model.ContactId{Dc: 1, Id: "00010203-0405-0607-0809-0a0b0c0d0e0f", Iss: "https://idp.example.org", Sub: "u1"}
	base := &adminpb.VoipService{Proxy: []string{"sip:sip.example.org;transport=tls"}}

	newManager := func(sessions *fakeSessions) *Manager {
		return &Manager{opts: Options{
			Sessions: sessions,
			Domains:  fakeDomains{name: "demo.example.org"},
			Voip:     model.VoipService{VoipService: base, SecretTTL: ttl},
		}}
	}
	newApp := func(voip *adminpb.VoipService) *model.Application {
		return model.NewApplication(&adminpb.InputApp{Dc: 1, Service: &adminpb.AppService{Voip: voip}})
	}
	newRPC := func(session *model.Authorization, app *model.Application) *Context {
		return &Context{Context: context.Background(), Date: now, App: app, Session: session}
	}

	t.Run("access_token with voip scope ; issues secret", func(t *testing.T) {
		sessions := &fakeSessions{}
		session := &model.Authorization{
			Id: "session-id", Dc: 1, Device: model.Device{Id: "device-1"}, Contact: contact,
			Grant: &model.AccessToken{Token: "t", Scope: []string{"chat", "voip"}},
		}
		account, err := newManager(sessions).GetVoipAccount(newRPC(session, newApp(nil)))
		if err != nil || account == nil {
			t.Fatalf("GetVoipAccount() = %v, %v", account, err)
		}
		if len(sessions.saved) != 1 || account.GetSecret() == "" || account.GetSecret() != session.Voip.Secret {
			t.Fatalf("secret not issued: saved=%d secret=%q", len(sessions.saved), account.GetSecret())
		}
		// random ; NOT the device [X-Webitel-Device]
		if account.GetAuthId() == "" || account.GetAuthId() == "device-1" || account.GetAuthId() != session.Voip.AuthId ||
			account.GetRealm() != "demo.example.org" {
			t.Errorf("GetVoipAccount() = %v", account)
		}

		// same secret, until half of the TTL elapsed
		c := newManager(sessions)
		rpc := newRPC(session, newApp(nil))
		rpc.Date = now.Add(ttl/2 - time.Minute)
		again, _ := c.GetVoipAccount(rpc)
		if again.GetSecret() != account.GetSecret() || again.GetAuthId() != account.GetAuthId() || len(sessions.saved) != 1 {
			t.Error("GetVoipAccount() rotated the fresh secret")
		}

		// rotated, once half of the TTL elapsed
		rpc.Date = now.Add(ttl/2 + time.Minute)
		rotated, _ := c.GetVoipAccount(rpc)
		if rotated.GetSecret() == account.GetSecret() || rotated.GetAuthId() == account.GetAuthId() || len(sessions.saved) != 2 {
			t.Error("GetVoipAccount() did not rotate the credentials (auth_id + secret)")
		}
	})

	t.Run("access_token without voip scope", func(t *testing.T) {
		session := &model.Authorization{
			Id: "session-id", Dc: 1, Device: model.Device{Id: "device-1"}, Contact: contact,
			Grant: &model.AccessToken{Token: "t", Scope: []string{"chat"}},
		}
		if account, err := newManager(&fakeSessions{}).GetVoipAccount(newRPC(session, newApp(nil))); account != nil || err != nil {
			t.Errorf("GetVoipAccount() = %v, %v ; want nil", account, err)
		}
	})

	t.Run("App JWT ; persists the session", func(t *testing.T) {
		sessions := &fakeSessions{}
		session := &model.Authorization{Dc: 1, Device: model.Device{Id: "device-1"}, Contact: contact}
		appVoip := &adminpb.VoipService{Proxy: []string{"sip:app.example.org"}}
		account, err := newManager(sessions).GetVoipAccount(newRPC(session, newApp(appVoip)))
		if err != nil || account == nil {
			t.Fatalf("GetVoipAccount() = %v, %v", account, err)
		}
		if session.Id != "created-session-id" || account.GetSecret() == "" {
			t.Errorf("session not persisted: id=%q secret=%q", session.Id, account.GetSecret())
		}
		if got := account.GetProxy(); len(got) != 1 || got[0] != "sip:app.example.org" {
			t.Errorf("GetVoipAccount().proxy = %v ; want the App settings", got)
		}
	})

	t.Run("App JWT ; calls disabled for the App", func(t *testing.T) {
		session := &model.Authorization{Dc: 1, Device: model.Device{Id: "device-1"}, Contact: contact}
		app := newApp(&adminpb.VoipService{Disabled: true})
		if account, _ := newManager(&fakeSessions{}).GetVoipAccount(newRPC(session, app)); account != nil {
			t.Errorf("GetVoipAccount() = %v ; want nil", account)
		}
	})

	t.Run("Webitel user", func(t *testing.T) {
		webitel := &model.ContactId{Dc: 1, Id: contact.Id, Iss: model.IssuerWebitel, Sub: "10"}
		session := &model.Authorization{Dc: 1, Device: model.Device{Id: "device-1"}, Contact: webitel}
		if account, _ := newManager(&fakeSessions{}).GetVoipAccount(newRPC(session, newApp(nil))); account != nil {
			t.Errorf("GetVoipAccount() = %v ; want nil", account)
		}
	})

	t.Run("no device", func(t *testing.T) {
		session := &model.Authorization{Dc: 1, Contact: contact, Grant: &model.AccessToken{Scope: []string{"voip"}}}
		if account, _ := newManager(&fakeSessions{}).GetVoipAccount(newRPC(session, newApp(nil))); account != nil {
			t.Errorf("GetVoipAccount() = %v ; want nil", account)
		}
	})
}

func TestVoipServiceAllowed(t *testing.T) {
	contact := &model.ContactId{Dc: 1, Id: "00010203-0405-0607-0809-0a0b0c0d0e0f", Iss: "https://idp.example.org", Sub: "u1"}
	device := model.Device{Id: "device-1"}
	enabled := &adminpb.VoipService{Proxy: []string{"sip:sip.example.org"}}

	c := &Manager{opts: Options{Voip: model.VoipService{VoipService: enabled}}}
	newApp := func(voip *adminpb.VoipService) *model.Application {
		return model.NewApplication(&adminpb.InputApp{Dc: 1, Service: &adminpb.AppService{Voip: voip}})
	}
	token := func(scope ...string) *model.AccessToken {
		return &model.AccessToken{Token: "t", Scope: scope}
	}

	tests := []struct {
		name    string
		session *model.Authorization
		app     *model.Application
		status  string // "" - allowed
	}{
		{"access_token with voip scope", &model.Authorization{Device: device, Contact: contact, Grant: token("chat", "voip")}, newApp(nil), ""},
		{"access_token with VOIP scope ; case-sensitive", &model.Authorization{Device: device, Contact: contact, Grant: token("VOIP")}, newApp(nil), "VOIP_SCOPE_REQUIRED"},
		{"access_token without voip scope", &model.Authorization{Device: device, Contact: contact, Grant: token("chat")}, newApp(nil), "VOIP_SCOPE_REQUIRED"},
		{"access_token ; calls disabled for the App", &model.Authorization{Device: device, Contact: contact, Grant: token("voip")}, newApp(&adminpb.VoipService{Disabled: true}), "VOIP_DISABLED"},
		{"App JWT", &model.Authorization{Device: device, Contact: contact}, newApp(nil), ""},
		{"App JWT ; calls disabled for the App", &model.Authorization{Device: device, Contact: contact}, newApp(&adminpb.VoipService{Disabled: true}), "VOIP_DISABLED"},
		{"no App, no access_token", &model.Authorization{Device: device, Contact: contact}, nil, "VOIP_NOT_SUPPORTED"},
		{"Webitel user", &model.Authorization{Device: device, Contact: &model.ContactId{Dc: 1, Id: contact.Id, Iss: "Webitel", Sub: "10"}, Grant: token("voip")}, newApp(nil), "VOIP_NOT_SUPPORTED"},
		{"no device", &model.Authorization{Contact: contact, Grant: token("voip")}, newApp(nil), "VOIP_NOT_SUPPORTED"},
		{"no session", nil, newApp(nil), "VOIP_NOT_SUPPORTED"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := c.VoipServiceAllowed(&Context{Context: context.Background(), App: tc.app, Session: tc.session})
			if tc.status == "" {
				if err != nil {
					t.Fatalf("VoipServiceAllowed() = %v ; want allowed", err)
				}
				return
			}
			e, ok := errors.FromError(err)
			if !ok || e.Code != 403 || e.Status != tc.status {
				t.Fatalf("VoipServiceAllowed() = %v ; want 403 %s", err, tc.status)
			}
		})
	}
}
