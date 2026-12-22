package v1

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"log/slog"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/webitel/im-account-service/internal/model"
	"github.com/webitel/im-account-service/internal/store"
	impb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

const secretKey = "plain-secret-key"

type secretStore struct {
	store.AppStore

	apps      []*model.Application
	createErr error
	searchErr error
	stored    int
	searches  int
}

func (s *secretStore) Search(req store.SearchAppRequest) (*model.ApplicationList, error) {
	s.searches++

	if s.searchErr != nil {
		return nil, s.searchErr
	}

	list := &model.ApplicationList{}

	for _, app := range s.apps {
		if req.Id == "" || app.Proto().GetId() == req.Id {
			list.Data = append(list.Data, app)
		}
	}

	return list, nil
}

func (s *secretStore) Create(req store.CreateAppRequest) (*model.Application, error) {
	if s.createErr != nil {
		return nil, s.createErr
	}

	s.stored++

	return req.App, nil
}

type certOption func(*x509.Certificate)

func withDNS(names ...string) certOption {
	return func(c *x509.Certificate) { c.DNSNames = names }
}

func verifiedPeer(name string, opts ...certOption) *peer.Peer {
	cert := &x509.Certificate{Subject: pkix.Name{CommonName: name}}
	for _, opt := range opts {
		opt(cert)
	}

	info := credentials.TLSInfo{State: tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{cert},
		VerifiedChains:   [][]*x509.Certificate{{cert}},
	}}

	return &peer.Peer{AuthInfo: info}
}

func unverifiedPeer(name string) *peer.Peer {
	cert := &x509.Certificate{Subject: pkix.Name{CommonName: name}}
	info := credentials.TLSInfo{State: tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}}

	return &peer.Peer{AuthInfo: info}
}

func peerContext(p *peer.Peer) context.Context {
	if p == nil {
		return context.Background()
	}

	return peer.NewContext(context.Background(), p)
}

func keyedApp(id string) *model.Application {
	return model.ProtoApplication(&impb.Application{
		Id: id,
		Service: &impb.AppService{PushService: &impb.PUSHServiceClient{
			WebPush: &impb.PushWebPushClient{PublicKey: "pub", PrivateKey: secretKey, CreatedAt: 7},
		}},
	})
}

func newSecretService(fake *secretStore, subject *string, logs *bytes.Buffer) *ApplicationService {
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	return NewApplicationService(
		fake, logger,
		WithWebPush(func() string { return *subject }),
		WithKeyClients([]string{"im-delivery-service"}),
	)
}

func TestGetWebPushSecret_Allowed(t *testing.T) {
	tests := []struct {
		name string
		peer *peer.Peer
	}{
		{"AC-S13-1 common name", verifiedPeer("im-delivery-service")},
		{"AC-S13-1 dns san", verifiedPeer("other", withDNS("x.example.com", "im-delivery-service"))},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			subject := "mailto:ops@example.com"
			fake := &secretStore{apps: []*model.Application{keyedApp("app-1"), keyedApp("app-2")}}

			var logs bytes.Buffer

			svc := newSecretService(fake, &subject, &logs)

			resp, err := svc.GetWebPushSecret(peerContext(tc.peer), &impb.GetWebPushSecretRequest{AppId: "app-1"})
			if err != nil {
				t.Fatalf("GetWebPushSecret() error = %v", err)
			}

			got := resp.GetWebPush()
			if got.GetPublicKey() != "pub" || got.GetPrivateKey() != secretKey || got.GetCreatedAt() != 7 {
				t.Errorf("web_push = %v, want pub/%s/7", got, secretKey)
			}

			if got.GetSubject() != subject {
				t.Errorf("subject = %q, want %q", got.GetSubject(), subject)
			}

			subject = "https://example.com"

			resp, err = svc.GetWebPushSecret(peerContext(tc.peer), &impb.GetWebPushSecretRequest{AppId: "app-1"})
			if err != nil || resp.GetWebPush().GetSubject() != subject {
				t.Errorf("subject after change = %q (err = %v), want %q", resp.GetWebPush().GetSubject(), err, subject)
			}

			if bytes.Contains(logs.Bytes(), []byte(secretKey)) {
				t.Error("AC-S13-2: the private key appears in logs")
			}
		})
	}
}

func TestGetWebPushSecret_Denied(t *testing.T) {
	tests := []struct {
		name string
		peer *peer.Peer
	}{
		{"AC-S13-2 no peer", nil},
		{"AC-S13-2 no tls", &peer.Peer{}},
		{"AC-S13-2 unverified cert", unverifiedPeer("im-delivery-service")},
		{"AC-S13-2 name not listed", verifiedPeer("im-gateway-service", withDNS("other.example.com"))},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			subject := ""
			fake := &secretStore{apps: []*model.Application{keyedApp("app-1")}}

			var logs bytes.Buffer

			resp, err := newSecretService(fake, &subject, &logs).
				GetWebPushSecret(peerContext(tc.peer), &impb.GetWebPushSecretRequest{AppId: "app-1"})

			if code := status.Code(err); code != codes.PermissionDenied {
				t.Errorf("code = %v, want %v (err = %v)", code, codes.PermissionDenied, err)
			}

			if resp != nil {
				t.Errorf("response = %v, want nil", resp)
			}

			if fake.searches != 0 {
				t.Errorf("store.Search called %d times before authorization, want 0", fake.searches)
			}

			if bytes.Contains(logs.Bytes(), []byte(secretKey)) {
				t.Error("the private key appears in logs")
			}
		})
	}
}

func TestGetWebPushSecret_NoClientsConfigured(t *testing.T) {
	fake := &secretStore{apps: []*model.Application{keyedApp("app-1")}}
	svc := NewApplicationService(fake, slog.Default(), WithWebPush(func() string { return "" }))

	_, err := svc.GetWebPushSecret(peerContext(verifiedPeer("im-delivery-service")), &impb.GetWebPushSecretRequest{AppId: "app-1"})
	if code := status.Code(err); code != codes.PermissionDenied {
		t.Errorf("AC-S13-2: code = %v, want %v (err = %v)", code, codes.PermissionDenied, err)
	}
}

func TestGetWebPushSecret_NotFound(t *testing.T) {
	keyless := model.ProtoApplication(&impb.Application{Id: "keyless"})
	tests := []struct {
		name  string
		appID string
	}{
		{"AC-S13-3 unknown app", "missing"},
		{"AC-S13-3 app without keys", "keyless"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			subject := ""
			fake := &secretStore{apps: []*model.Application{keyedApp("app-1"), keyless}}

			var logs bytes.Buffer

			_, err := newSecretService(fake, &subject, &logs).
				GetWebPushSecret(peerContext(verifiedPeer("im-delivery-service")), &impb.GetWebPushSecretRequest{AppId: tc.appID})

			if code := status.Code(err); code != codes.NotFound {
				t.Errorf("code = %v, want %v (err = %v)", code, codes.NotFound, err)
			}

			if got := errorStatus(err); got != "NO_WEB_PUSH_KEY" {
				t.Errorf("status = %q, want NO_WEB_PUSH_KEY", got)
			}
		})
	}
}

func TestGetWebPushSecret_EmptyAppID(t *testing.T) {
	subject := ""
	fake := &secretStore{apps: []*model.Application{keyedApp("app-1")}}

	var logs bytes.Buffer

	_, err := newSecretService(fake, &subject, &logs).
		GetWebPushSecret(peerContext(verifiedPeer("im-delivery-service")), &impb.GetWebPushSecretRequest{})

	if code := status.Code(err); code != codes.InvalidArgument {
		t.Errorf("AC-S13-3: code = %v, want %v (err = %v)", code, codes.InvalidArgument, err)
	}

	if fake.searches != 0 {
		t.Errorf("AC-S13-3: store.Search called %d times, want 0", fake.searches)
	}
}
