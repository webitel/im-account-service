package model

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
	authpb "github.com/webitel/im-account-service/proto/gen/im/service/auth/v1"
)

func TestVoipUserId(t *testing.T) {
	// 0x00..0x0f bytes ; matches SQL: rtrim(translate(encode(uuid_send(id), 'base64'), '+/', '-_'), '=')
	got := VoipUserId("00010203-0405-0607-0809-0a0b0c0d0e0f")
	if want := "AAECAwQFBgcICQoLDA0ODw"; got != want {
		t.Errorf("VoipUserId() = %q, want %q", got, want)
	}
	if n := len(VoipUserId("f3ffbfae-e451-4d33-b367-607eab64bf95")); n != 22 {
		t.Errorf("len(VoipUserId()) = %d, want 22", n)
	}
	// url-safe alphabet
	if got := VoipUserId("fbffbfff-ffff-ffff-ffff-ffffffffffff"); strings.ContainsAny(got, "+/=") || got[:4] != "-_-_" {
		t.Errorf("VoipUserId(url-safe) = %q", got)
	}
	if got := VoipUserId("not-a-uuid"); got != "" {
		t.Errorf("VoipUserId(invalid) = %q, want empty", got)
	}
}

func TestSelectVoipService(t *testing.T) {
	base := &adminpb.VoipService{
		Proxy:      []string{"sip:base.example.org;transport=tls;lr"},
		WsUri:      "wss://base.example.org/ws",
		IceServers: []*adminpb.VoipIceServer{{Urls: []string{"stun:base.example.org"}}},
		Video:      wrapperspb.Bool(true),
	}

	if got := SelectVoipService(base, nil); got != base {
		t.Errorf("SelectVoipService(base, nil) = %v, want base", got)
	}
	if got := SelectVoipService(nil, nil); got != nil {
		t.Errorf("SelectVoipService(nil, nil) = %v, want nil", got)
	}

	// app as a whole ; NOTHING inherited from base (ws_uri, ice_servers, video)
	app := &adminpb.VoipService{Proxy: []string{"sip:app.example.org:5061;transport=tls;lr"}}
	got := SelectVoipService(base, app)
	if got != app || got.GetWsUri() != "" || len(got.GetIceServers()) != 0 || got.GetVideo() != nil {
		t.Errorf("SelectVoipService(base, app) = %v, want app as is", got)
	}

	if got := SelectVoipService(base, &adminpb.VoipService{Disabled: true}); IsVoipServiceEnabled(got) {
		t.Errorf("SelectVoipService(base, disabled) = %v, want disabled", got)
	}
	if got := SelectVoipService(nil, app); got != app {
		t.Errorf("SelectVoipService(nil, app) = %v, want app", got)
	}
}

func TestIsVoipServiceEnabled(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   *adminpb.VoipService
		want bool
	}{
		{"nil", nil, false},
		{"empty", &adminpb.VoipService{}, false},
		{"proxy", &adminpb.VoipService{Proxy: []string{"sip:x"}}, true},
		{"ws_uri", &adminpb.VoipService{WsUri: "wss://x"}, true},
		{"disabled", &adminpb.VoipService{Disabled: true, Proxy: []string{"sip:x"}}, false},
	} {
		if got := IsVoipServiceEnabled(tc.in); got != tc.want {
			t.Errorf("IsVoipServiceEnabled(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestTURNCredentials(t *testing.T) {
	secret := []byte("north")
	username, credential := TURNCredentials(secret, "device-1", 1700000000)
	if username != "1700000000:device-1" {
		t.Errorf("username = %q", username)
	}
	mac := hmac.New(sha1.New, secret)
	mac.Write([]byte(username))
	if want := base64.StdEncoding.EncodeToString(mac.Sum(nil)); credential != want {
		t.Errorf("credential = %q, want %q", credential, want)
	}
}

func TestNewVoipAccount(t *testing.T) {
	now := time.Unix(1700000000, 0)
	opts := &adminpb.VoipService{
		Proxy:     []string{"sip:sip.example.org:5061;transport=tls;lr"},
		Registrar: "sip:example.org;transport=tls",
		Expires:   600,
		Video:     wrapperspb.Bool(true),
		IceServers: []*adminpb.VoipIceServer{
			{Urls: []string{"stun:stun.example.org:3478"}},
			{
				Urls:        []string{"turn:turn.example.org:3478"},
				Credentials: &adminpb.VoipIceServer_Secret{Secret: []byte("north")},
				Ttl:         3600,
			},
			{
				Urls: []string{"turns:turn.example.org:5349"},
				Credentials: &adminpb.VoipIceServer_Static{Static: &adminpb.VoipIceStaticCredentials{
					Username: "u", Credential: "p",
				}},
			},
		},
		Media: &adminpb.VoipMediaConfig{
			Srtp:   adminpb.VoipSRTPMode_VOIP_SRTP_MODE_MANDATORY,
			Keying: []adminpb.VoipSRTPKeying{adminpb.VoipSRTPKeying_VOIP_SRTP_KEYING_SDES},
			Codecs: []string{"opus"},
		},
	}

	got := NewVoipAccount(VoipAccountRequest{
		Date:        now,
		Realm:       " Demo.Example.ORG ",
		AuthId:      "sip-auth-id",
		Secret:      "sip-secret",
		ContactId:   "00010203-0405-0607-0809-0a0b0c0d0e0f",
		DisplayName: "John Doe",
		Service:     opts,
	})

	turnUser, turnPass := TURNCredentials([]byte("north"), "sip-auth-id", now.Unix()+3600)
	want := &authpb.VoipAccount{
		Proxy:       []string{"sip:sip.example.org:5061;transport=tls;lr"},
		Realm:       "demo.example.org",
		UserId:      "AAECAwQFBgcICQoLDA0ODw",
		AuthId:      "sip-auth-id",
		Secret:      "sip-secret",
		Video:       true,
		DisplayName: "John Doe",
		Registrar:   "sip:example.org;transport=tls",
		Expires:     600,
		IceServers: []*authpb.IceServer{
			{Urls: []string{"stun:stun.example.org:3478"}},
			{
				Urls:       []string{"turn:turn.example.org:3478"},
				Username:   turnUser,
				Credential: turnPass,
				ExpiresAt:  now.Unix() + 3600,
			},
			{Urls: []string{"turns:turn.example.org:5349"}, Username: "u", Credential: "p"},
		},
		Media: &authpb.VoipMedia{
			Srtp:   authpb.SRTPMode_SRTP_MODE_MANDATORY,
			Keying: []authpb.SRTPKeying{authpb.SRTPKeying_SRTP_KEYING_SDES},
			Codecs: []string{"opus"},
		},
	}
	if !proto.Equal(got, want) {
		t.Errorf("NewVoipAccount() =\n%v\nwant\n%v", got, want)
	}

	// incomplete / disabled
	for name, req := range map[string]VoipAccountRequest{
		"disabled":   {Service: &adminpb.VoipService{}, Realm: "r", ContactId: "00010203-0405-0607-0809-0a0b0c0d0e0f", AuthId: "d", Secret: "s"},
		"no realm":   {Service: opts, ContactId: "00010203-0405-0607-0809-0a0b0c0d0e0f", AuthId: "d", Secret: "s"},
		"no auth id": {Service: opts, Realm: "r", ContactId: "00010203-0405-0607-0809-0a0b0c0d0e0f", Secret: "s"},
		"no contact": {Service: opts, Realm: "r", AuthId: "d", Secret: "s"},
		"no secret":  {Service: opts, Realm: "r", ContactId: "00010203-0405-0607-0809-0a0b0c0d0e0f", AuthId: "d"},
	} {
		if got := NewVoipAccount(req); got != nil {
			t.Errorf("NewVoipAccount(%s) = %v, want nil", name, got)
		}
	}
}

func TestValidateVoipService(t *testing.T) {
	valid := []*adminpb.VoipService{
		nil,
		{Disabled: true},
		{Disabled: true, WsUri: "x"}, // ignored when disabled
		{WsUri: "wss://sip.example.org/ws"},
		{
			Proxy:     []string{"sip:sip.example.org:5061;transport=tls;lr", "SIPS:sip.example.org"},
			Registrar: "sip:example.org",
			WsUri:     "wss://sip.example.org/ws",
			IceServers: []*adminpb.VoipIceServer{
				{Urls: []string{"stun:stun.example.org"}},
				{Urls: []string{"turn:turn.example.org"}, Credentials: &adminpb.VoipIceServer_Secret{Secret: []byte("s")}},
			},
		},
	}
	for i, in := range valid {
		if err := ValidateVoipService(in); err != nil {
			t.Errorf("ValidateVoipService(valid[%d]) = %v, want nil", i, err)
		}
	}

	const proxy = "sip:sip.example.org"
	ice := func(ice ...*adminpb.VoipIceServer) *adminpb.VoipService {
		return &adminpb.VoipService{Proxy: []string{proxy}, IceServers: ice}
	}
	invalid := map[string]*adminpb.VoipService{
		"empty":           {},
		"incomplete":      {Video: wrapperspb.Bool(true), IceServers: []*adminpb.VoipIceServer{{Urls: []string{"stun:x"}}}},
		"proxy scheme":    {Proxy: []string{"http://sip.example.org"}},
		"registrar":       {Proxy: []string{proxy}, Registrar: "example.org"},
		"ws_uri":          {WsUri: "https://sip.example.org/ws"},
		"expires":         {Proxy: []string{proxy}, Expires: -1},
		"ice no urls":     ice(&adminpb.VoipIceServer{}),
		"ice bad url":     ice(&adminpb.VoipIceServer{Urls: []string{"http://x"}}),
		"turn no creds":   ice(&adminpb.VoipIceServer{Urls: []string{"turn:x"}}),
		"turn empty key":  ice(&adminpb.VoipIceServer{Urls: []string{"turn:x"}, Credentials: &adminpb.VoipIceServer_Secret{}}),
		"turn static bad": ice(&adminpb.VoipIceServer{Urls: []string{"turn:x"}, Credentials: &adminpb.VoipIceServer_Static{Static: &adminpb.VoipIceStaticCredentials{Username: "u"}}}),
		"ice ttl":         ice(&adminpb.VoipIceServer{Urls: []string{"stun:x"}, Ttl: -1}),
	}
	for name, in := range invalid {
		if code := status.Code(ValidateVoipService(in)); code != codes.InvalidArgument {
			t.Errorf("ValidateVoipService(%s) code = %v, want %v", name, code, codes.InvalidArgument)
		}
	}

	// wired into ValidateInputApp
	bad := &adminpb.InputApp{Service: &adminpb.AppService{Voip: &adminpb.VoipService{WsUri: "x"}}}
	if code := status.Code(ValidateInputApp(bad)); code != codes.InvalidArgument {
		t.Errorf("ValidateInputApp(bad voip) code = %v, want %v", code, codes.InvalidArgument)
	}
}

func TestVoipCredentials(t *testing.T) {
	now := time.Unix(1700000000, 0)
	ttl := 48 * time.Hour

	secret, err := NewVoipCredentials(now, ttl)
	if err != nil {
		t.Fatal(err)
	}
	if len(secret.Secret) != 43 || strings.ContainsAny(secret.Secret, "+/=") {
		t.Errorf("NewVoipCredentials().Secret = %q ; want 43 url-safe chars", secret.Secret)
	}
	if len(secret.AuthId) != 22 || strings.ContainsAny(secret.AuthId, "+/=") {
		t.Errorf("NewVoipCredentials().AuthId = %q ; want 22 url-safe chars", secret.AuthId)
	}
	if !secret.IssuedAt.Equal(now) {
		t.Errorf("NewVoipCredentials().IssuedAt = %v, want %v", secret.IssuedAt, now)
	}
	if !secret.ExpiresAt.Equal(now.Add(ttl)) {
		t.Errorf("NewVoipCredentials().ExpiresAt = %v, want %v", secret.ExpiresAt, now.Add(ttl))
	}
	if other, _ := NewVoipCredentials(now, ttl); other.Secret == secret.Secret || other.AuthId == secret.AuthId {
		t.Error("NewVoipCredentials() must be random")
	}
	if def, _ := NewVoipCredentials(now, 0); !def.ExpiresAt.Equal(now.Add(DefaultVoipCredentialsTTL)) {
		t.Errorf("NewVoipCredentials(ttl=0).ExpiresAt = %v, want default TTL", def.ExpiresAt)
	}

	for _, tc := range []struct {
		name string
		in   VoipCredentials
		at   time.Time
		want bool
	}{
		{"none", VoipCredentials{}, now, true},
		{"no auth id", VoipCredentials{Secret: secret.Secret, ExpiresAt: secret.ExpiresAt}, now, true},
		{"fresh", secret, now, false},
		{"before half", secret, now.Add(ttl/2 - time.Second), false},
		{"after half ; daily", secret, now.Add(ttl/2 + time.Second), true},
		{"expired", secret, now.Add(ttl), true},
	} {
		if got := tc.in.NeedsRotation(tc.at, ttl); got != tc.want {
			t.Errorf("NeedsRotation(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
