package v1

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/webitel/im-account-service/infra/pubsub/factory"
	"github.com/webitel/im-account-service/internal/errors"
	"github.com/webitel/im-account-service/internal/model"
	"github.com/webitel/im-account-service/internal/service"
	"github.com/webitel/im-account-service/internal/service/updates"
	"github.com/webitel/im-account-service/internal/store"
	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
	v1 "github.com/webitel/im-account-service/proto/gen/im/service/auth/v1"
	contactpb "github.com/webitel/im-account-service/proto/gen/im/service/contact/v1"
)

// region: fakes

type fakePublisher struct {
	topics []string
	msgs   []*message.Message
}

func (p *fakePublisher) Publish(topic string, msgs ...*message.Message) error {
	for _, msg := range msgs {
		p.topics = append(p.topics, topic)
		p.msgs = append(p.msgs, msg)
	}

	return nil
}

func (p *fakePublisher) Close() error { return nil }

type fakeSubscriber struct{}

func (fakeSubscriber) Subscribe(context.Context, string) (<-chan *message.Message, error) {
	return make(chan *message.Message), nil
}

func (fakeSubscriber) Close() error { return nil }

type fakeFactory struct{ pub *fakePublisher }

func (f fakeFactory) BuildSubscriber(string, *factory.SubscriberConfig) (message.Subscriber, error) {
	return fakeSubscriber{}, nil
}

func (f fakeFactory) BuildPublisher(*factory.PublisherConfig) (message.Publisher, error) {
	return f.pub, nil
}

type fakeBroker struct {
	router  *message.Router
	factory fakeFactory
}

func (b fakeBroker) GetRouter() *message.Router  { return b.router }
func (b fakeBroker) GetFactory() factory.Factory { return b.factory }

type fakeSessions struct {
	store.SessionStore

	data    []*model.Authorization
	deleted []string
}

func (s *fakeSessions) Search(req store.ListSessionRequest) (*model.SessionList, error) {
	res := &model.SessionList{}

	for _, row := range s.data {
		if slices.Contains(s.deleted, row.Id) {
			continue
		}

		if req.Token != "" && (row.Grant == nil || row.Grant.Token != req.Token) {
			continue
		}

		if req.Id != "" && row.Id != req.Id {
			continue
		}

		res.Data = append(res.Data, row)
	}

	return res, nil
}

func (s *fakeSessions) Delete(_ context.Context, id string) error {
	s.deleted = append(s.deleted, id)

	return nil
}

type fakeContacts struct {
	contactpb.ContactsClient

	contacts []*contactpb.Contact

	linkReq *contactpb.LinkContactsRequest
	link    *contactpb.ContactLink
	linkErr error

	getLinkReq *contactpb.GetContactLinkRequest
	getLink    *contactpb.ContactLink
	getLinkErr error
}

func (c *fakeContacts) SearchContact(_ context.Context, in *contactpb.SearchContactRequest, _ ...grpc.CallOption) (*contactpb.ContactList, error) {
	res := &contactpb.ContactList{}

	for _, row := range c.contacts {
		if len(in.GetIds()) > 0 && !slices.Contains(in.GetIds(), row.GetId()) {
			continue
		}

		if len(in.GetSubjects()) > 0 && !slices.Contains(in.GetSubjects(), row.GetSubject()) {
			continue
		}

		res.Contacts = append(res.Contacts, row)
	}

	return res, nil
}

func (c *fakeContacts) LinkContacts(_ context.Context, in *contactpb.LinkContactsRequest, _ ...grpc.CallOption) (*contactpb.ContactLink, error) {
	c.linkReq = in
	if c.linkErr != nil {
		return nil, c.linkErr
	}

	if c.link != nil {
		return c.link, nil
	}

	return &contactpb.ContactLink{
		SourceId: in.GetSourceId(),
		TargetId: in.GetTargetId(),
		State:    contactpb.ContactLinkState_CONTACT_LINK_STATE_PENDING,
	}, nil
}

func (c *fakeContacts) GetContactLink(_ context.Context, in *contactpb.GetContactLinkRequest, _ ...grpc.CallOption) (*contactpb.ContactLink, error) {
	c.getLinkReq = in

	return c.getLink, c.getLinkErr
}

// endregion: fakes

const (
	linkAppId    = "app-1"
	linkDeviceId = "dev-1"
	guestId      = "11111111-1111-4111-8111-111111111111"
	targetId     = "22222222-2222-4222-8222-222222222222"
	guestToken   = "guesttoken"
)

type linkFixture struct {
	api      *AccountService
	rpc      *service.Context
	sessions *fakeSessions
	contacts *fakeContacts
	pub      *fakePublisher
}

type linkSetup struct {
	identityLink *adminpb.IdentityLink
	guest        *contactpb.Contact
	session      *model.Authorization
}

func newLinkFixture(t *testing.T, setup func(*linkSetup)) *linkFixture {
	t.Helper()

	opts := &linkSetup{
		identityLink: &adminpb.IdentityLink{Enabled: true, Issuers: []string{"widget"}},
		guest: &contactpb.Contact{
			Id:       guestId,
			DomainId: 1,
			AppId:    linkAppId,
			IssId:    "widget",
			Subject:  "guest-1",
			Type:     "widget",
			Name:     "Guest",
		},
		session: &model.Authorization{
			Dc:     1,
			Id:     "session-guest",
			AppId:  linkAppId,
			Device: model.Device{Id: linkDeviceId},
			Contact: &model.ContactId{
				Dc: 1, Id: guestId, Iss: "widget", Sub: "guest-1",
			},
			Grant: &model.AccessToken{Token: guestToken},
		},
	}
	if setup != nil {
		setup(opts)
	}

	app := model.ProtoApplication(&adminpb.Application{
		Dc: 1,
		Id: linkAppId,
		Clients: &adminpb.AppClients{
			IDp: map[string]string{
				"widget":   "widget",
				"customer": "customer",
			},
			IdentityLink: opts.identityLink,
		},
	})

	router, err := message.NewRouter(message.RouterConfig{}, watermill.NopLogger{})
	if err != nil {
		t.Fatal(err)
	}

	pub := &fakePublisher{}
	sessions := &fakeSessions{data: []*model.Authorization{opts.session}}
	contacts := &fakeContacts{contacts: []*contactpb.Contact{opts.guest}}

	mgr, err := service.New(service.Options{
		Logger:   slog.Default(),
		Broker:   fakeBroker{router: router, factory: fakeFactory{pub: pub}},
		Sessions: sessions,
		Contacts: contacts,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Target: customer JWT authorized (JWKs verification is out of scope)
	rpc, err := mgr.GetContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	target := &model.Contact{
		Dc: 1, Id: targetId, App: linkAppId,
		Iss: "customer", Sub: "user-1", Type: "customer",
		Name: "John Doe", Email: "john@example.com",
	}
	rpc.Dc = 1
	rpc.App = app
	rpc.Device = &model.Device{Id: linkDeviceId}
	rpc.Contact = target
	rpc.Session = &model.Authorization{
		Dc: 1, AppId: linkAppId, Date: rpc.Date,
		Device: model.Device{Id: linkDeviceId},
		Contact: &model.ContactId{
			Dc: 1, Id: targetId, Iss: "customer", Sub: "user-1",
		},
	}

	return &linkFixture{
		api:      NewAccountService(mgr),
		rpc:      rpc,
		sessions: sessions,
		contacts: contacts,
		pub:      pub,
	}
}

func errorStatus(err error) string {
	if e, ok := errors.FromError(err); ok && e != nil {
		return e.Status
	}

	return ""
}

func TestLinkIdentity_Rejected(t *testing.T) {
	past := time.Now().Add(-time.Hour)

	tests := []struct {
		name   string
		setup  func(*linkSetup)
		token  string
		code   codes.Code
		status string
	}{
		{
			name: "flag off",
			setup: func(s *linkSetup) {
				s.identityLink = &adminpb.IdentityLink{Enabled: false}
			},
			code:   codes.PermissionDenied,
			status: "IDENTITY_LINK_DISABLED",
		},
		{
			name: "flag not configured",
			setup: func(s *linkSetup) {
				s.identityLink = nil
			},
			code:   codes.PermissionDenied,
			status: "IDENTITY_LINK_DISABLED",
		},
		{
			name: "issuer not allowed",
			setup: func(s *linkSetup) {
				s.identityLink.Issuers = []string{"other"}
			},
			code:   codes.PermissionDenied,
			status: "IDENTITY_LINK_ISSUER_NOT_ALLOWED",
		},
		{
			name: "no issuers configured",
			setup: func(s *linkSetup) {
				s.identityLink.Issuers = nil
			},
			code:   codes.PermissionDenied,
			status: "IDENTITY_LINK_ISSUER_NOT_ALLOWED",
		},
		{
			name: "JWT login issuer as guest",
			setup: func(s *linkSetup) {
				s.identityLink.Issuers = []string{"widget", "customer"}
				s.guest.IssId = "customer"
				s.session.Contact.Iss = "customer"
			},
			code:   codes.PermissionDenied,
			status: "IDENTITY_LINK_ISSUER_NOT_ALLOWED",
		},
		{
			name: "issuer not in app iDp",
			setup: func(s *linkSetup) {
				s.guest.IssId = "unknown"
				s.session.Contact.Iss = "unknown"
			},
			code:   codes.PermissionDenied,
			status: "IDENTITY_LINK_ISSUER_NOT_ALLOWED",
		},
		{
			name: "foreign device",
			setup: func(s *linkSetup) {
				s.session.Device.Id = "dev-2"
			},
			code: codes.Unauthenticated,
		},
		{
			name: "other app session",
			setup: func(s *linkSetup) {
				s.session.AppId = "app-2"
			},
			code: codes.Unauthenticated,
		},
		{
			name: "other app contact",
			setup: func(s *linkSetup) {
				s.guest.AppId = "app-2"
			},
			code:   codes.PermissionDenied,
			status: "IDENTITY_LINK_FOREIGN_SESSION",
		},
		{
			name: "other domain",
			setup: func(s *linkSetup) {
				s.session.Dc = 2
				s.session.Contact.Dc = 2
				s.guest.DomainId = 2
			},
			code:   codes.PermissionDenied,
			status: "IDENTITY_LINK_FOREIGN_SESSION",
		},
		{
			name: "revoked guest token",
			setup: func(s *linkSetup) {
				s.session.Grant.Revoked = &past
			},
			code: codes.Unauthenticated,
		},
		{
			name:  "unknown guest token",
			token: "im:unknown",
			code:  codes.Unauthenticated,
		},
		{
			name:  "guest token without im: prefix",
			token: guestToken,
			code:  codes.Unauthenticated,
		},
		{
			name: "webitel as source",
			setup: func(s *linkSetup) {
				s.guest.IssId = model.WebitelIssuer
				s.guest.Type = model.WebitelIssuer
				s.session.Contact.Iss = model.WebitelIssuer
			},
			code:   codes.PermissionDenied,
			status: "IDENTITY_LINK_SOURCE_NOT_ALLOWED",
		},
		{
			name: "bot as source",
			setup: func(s *linkSetup) {
				s.guest.IsBot = true
			},
			code:   codes.PermissionDenied,
			status: "IDENTITY_LINK_SOURCE_NOT_ALLOWED",
		},
		{
			name: "source is target",
			setup: func(s *linkSetup) {
				s.guest.Id = targetId
				s.session.Contact.Id = targetId
			},
			code:   codes.InvalidArgument,
			status: "IDENTITY_LINK_SAME_CONTACT",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newLinkFixture(t, tc.setup)

			token := tc.token
			if token == "" {
				token = "im:" + guestToken
			}

			res, err := fx.api.linkGuestIdentity(fx.rpc, &v1.LinkIdentityRequest{
				GuestAccessToken: token,
			})
			if err == nil {
				t.Fatalf("linkGuestIdentity() = %v, want error", res)
			}

			if code := status.Code(err); code != tc.code {
				t.Errorf("code = %v, want %v (err = %v)", code, tc.code, err)
			}

			if tc.status != "" && errorStatus(err) != tc.status {
				t.Errorf("status = %q, want %q (err = %v)", errorStatus(err), tc.status, err)
			}

			if fx.contacts.linkReq != nil {
				t.Error("contacts.LinkContacts must not be called")
			}

			if len(fx.sessions.deleted) != 0 {
				t.Errorf("sessions deleted = %v, want none", fx.sessions.deleted)
			}

			if len(fx.pub.topics) != 0 {
				t.Errorf("published = %v, want none", fx.pub.topics)
			}
		})
	}
}

func TestLinkIdentity_Success(t *testing.T) {
	fx := newLinkFixture(t, func(s *linkSetup) {
		s.identityLink.Issuers = []string{"widget"}
	})

	res, err := fx.api.linkGuestIdentity(fx.rpc, &v1.LinkIdentityRequest{
		GuestAccessToken: "im:" + guestToken,
	})
	if err != nil {
		t.Fatalf("linkGuestIdentity() error = %v", err)
	}

	req := fx.contacts.linkReq
	if req == nil {
		t.Fatal("contacts.LinkContacts not called")
	}

	if req.GetDomainId() != 1 || req.GetSourceId() != guestId || req.GetTargetId() != targetId ||
		req.GetAppId() != linkAppId || req.GetSessionId() != "session-guest" || req.GetDeviceId() != linkDeviceId {
		t.Errorf("LinkContacts request = %v", req)
	}

	if !slices.Equal(fx.sessions.deleted, []string{"session-guest"}) {
		t.Errorf("sessions deleted = %v, want [session-guest]", fx.sessions.deleted)
	}

	if !res.GetPending() || res.GetAlreadyLinked() {
		t.Errorf("pending = %v, already_linked = %v ; want true, false", res.GetPending(), res.GetAlreadyLinked())
	}

	assertLinkContacts(t, res)

	if !slices.Equal(fx.pub.topics, []string{"updates.contact.linked.1"}) {
		t.Fatalf("published topics = %v, want [updates.contact.linked.1]", fx.pub.topics)
	}

	msg := fx.pub.msgs[0]
	if typ := msg.Metadata[updates.MessageTypeHeader]; typ != "webitel.im.service.auth.v1.UpdateContactLinked" {
		t.Errorf("message type = %q", typ)
	}

	var update v1.UpdateContactLinked
	if err := updates.DefaultCodec.Decode(msg.Payload, &update); err != nil {
		t.Fatalf("decode update: %v", err)
	}

	if update.GetSource().GetId() != "session-guest" || update.GetSource().GetContact().GetId() != guestId {
		t.Errorf("update.source = %v", update.GetSource())
	}

	if update.GetTarget().GetId() != targetId || update.GetTarget().GetName() != "John Doe" {
		t.Errorf("update.target = %v", update.GetTarget())
	}

	if update.GetTarget().GetEmail() != "" {
		t.Error("update.target must not carry identity claims (email)")
	}

	// guest token revoked
	_, err = fx.api.linkGuestIdentity(fx.rpc, &v1.LinkIdentityRequest{
		GuestAccessToken: "im:" + guestToken,
	})
	if code := status.Code(err); code != codes.Unauthenticated {
		t.Errorf("reuse guest token: code = %v, want %v", code, codes.Unauthenticated)
	}
}

func TestLinkIdentity_AlreadyLinked(t *testing.T) {
	t.Run("same target is idempotent", func(t *testing.T) {
		fx := newLinkFixture(t, nil)
		fx.contacts.link = &contactpb.ContactLink{
			SourceId:      guestId,
			TargetId:      targetId,
			State:         contactpb.ContactLinkState_CONTACT_LINK_STATE_COMPLETED,
			AlreadyLinked: true,
		}

		res, err := fx.api.linkGuestIdentity(fx.rpc, &v1.LinkIdentityRequest{
			GuestAccessToken: "im:" + guestToken,
		})
		if err != nil {
			t.Fatalf("linkGuestIdentity() error = %v", err)
		}

		if !res.GetAlreadyLinked() || res.GetPending() {
			t.Errorf("already_linked = %v, pending = %v ; want true, false", res.GetAlreadyLinked(), res.GetPending())
		}

		assertLinkContacts(t, res)
	})

	t.Run("completed link implies already_linked", func(t *testing.T) {
		fx := newLinkFixture(t, nil)
		fx.contacts.link = &contactpb.ContactLink{
			SourceId: guestId,
			TargetId: targetId,
			State:    contactpb.ContactLinkState_CONTACT_LINK_STATE_COMPLETED,
		}

		res, err := fx.api.linkGuestIdentity(fx.rpc, &v1.LinkIdentityRequest{
			GuestAccessToken: "im:" + guestToken,
		})
		if err != nil {
			t.Fatalf("linkGuestIdentity() error = %v", err)
		}

		if !res.GetAlreadyLinked() || res.GetPending() {
			t.Errorf("already_linked = %v, pending = %v ; want true, false", res.GetAlreadyLinked(), res.GetPending())
		}
	})

	t.Run("another target propagated as 409", func(t *testing.T) {
		fx := newLinkFixture(t, nil)
		fx.contacts.linkErr = status.Error(codes.AlreadyExists, "contact: source already linked")

		_, err := fx.api.linkGuestIdentity(fx.rpc, &v1.LinkIdentityRequest{
			GuestAccessToken: "im:" + guestToken,
		})
		if code := status.Code(err); code != codes.AlreadyExists {
			t.Fatalf("code = %v, want %v (err = %v)", code, codes.AlreadyExists, err)
		}

		if e, _ := errors.FromError(err); e == nil || e.Code != 409 || e.Status != "IDENTITY_ALREADY_LINKED" {
			t.Errorf("error = %v, want (409) IDENTITY_ALREADY_LINKED", err)
		}

		if len(fx.sessions.deleted) != 0 || len(fx.pub.topics) != 0 {
			t.Error("guest session must stay on conflict")
		}
	})
}

func TestLinkIdentity_Retry(t *testing.T) {
	tests := []struct {
		name    string
		link    *contactpb.ContactLink
		linkErr error
		code    codes.Code
	}{
		{
			name: "pending",
			link: &contactpb.ContactLink{
				SourceId: guestId,
				TargetId: targetId,
				State:    contactpb.ContactLinkState_CONTACT_LINK_STATE_PENDING,
			},
			code: codes.OK,
		},
		{
			name: "completed",
			link: &contactpb.ContactLink{
				SourceId: guestId,
				TargetId: targetId,
				State:    contactpb.ContactLinkState_CONTACT_LINK_STATE_COMPLETED,
			},
			code: codes.OK,
		},
		{
			name: "unspecified state",
			link: &contactpb.ContactLink{
				SourceId: guestId,
				TargetId: targetId,
			},
			code: codes.InvalidArgument,
		},
		{
			name: "source contact not found",
			link: &contactpb.ContactLink{
				SourceId: "33333333-3333-4333-8333-333333333333",
				TargetId: targetId,
				State:    contactpb.ContactLinkState_CONTACT_LINK_STATE_PENDING,
			},
			code: codes.NotFound,
		},
		{
			name:    "no link found",
			linkErr: status.Error(codes.NotFound, "contact link not found"),
			code:    codes.InvalidArgument,
		},
		{
			name: "no link (empty)",
			link: &contactpb.ContactLink{},
			code: codes.InvalidArgument,
		},
		{
			name:    "contacts unavailable",
			linkErr: status.Error(codes.Unavailable, "unavailable"),
			code:    codes.Unavailable,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newLinkFixture(t, nil)
			fx.contacts.getLink = tc.link
			fx.contacts.getLinkErr = tc.linkErr

			res, err := fx.api.linkGuestIdentity(fx.rpc, &v1.LinkIdentityRequest{})

			if code := status.Code(err); code != tc.code {
				t.Fatalf("code = %v, want %v (err = %v)", code, tc.code, err)
			}

			if req := fx.contacts.getLinkReq; req.GetTargetId() != targetId || req.GetDomainId() != 1 {
				t.Errorf("GetContactLink request = %v", req)
			}

			if fx.contacts.linkReq != nil || len(fx.sessions.deleted) != 0 || len(fx.pub.topics) != 0 {
				t.Error("retry must not link, revoke or publish")
			}

			if tc.code == codes.InvalidArgument && errorStatus(err) != "IDENTITY_LINK_NOT_PENDING" {
				t.Errorf("status = %q, want IDENTITY_LINK_NOT_PENDING", errorStatus(err))
			}

			if err != nil {
				return
			}

			wantPending := tc.link.GetState() == contactpb.ContactLinkState_CONTACT_LINK_STATE_PENDING
			if res.GetPending() != wantPending || !res.GetAlreadyLinked() {
				t.Errorf("pending = %v, already_linked = %v ; want %v, true", res.GetPending(), res.GetAlreadyLinked(), wantPending)
			}

			assertLinkContacts(t, res)
		})
	}

	t.Run("flag off", func(t *testing.T) {
		fx := newLinkFixture(t, func(s *linkSetup) {
			s.identityLink.Enabled = false
		})

		_, err := fx.api.linkGuestIdentity(fx.rpc, &v1.LinkIdentityRequest{})
		if code := status.Code(err); code != codes.PermissionDenied {
			t.Errorf("code = %v, want %v", code, codes.PermissionDenied)
		}

		if fx.contacts.getLinkReq != nil {
			t.Error("contacts.GetContactLink must not be called")
		}
	})
}

// gateway requires ( id, sub, iss, dc ) of both contacts and ( dc, app_id ) of the authorization
func assertLinkContacts(t *testing.T, res *v1.LinkIdentityResponse) {
	t.Helper()

	src, dst := res.GetSource(), res.GetTarget()
	if src.GetId() != guestId || src.GetIss() != "widget" || src.GetSub() != "guest-1" || src.GetDc() != 1 {
		t.Errorf("source = %v", src)
	}

	if dst.GetId() != targetId || dst.GetIss() != "customer" || dst.GetSub() != "user-1" || dst.GetDc() != 1 {
		t.Errorf("target = %v", dst)
	}

	authN := res.GetAuthorization()
	if authN.GetDc() != 1 || authN.GetAppId() != linkAppId || !authN.GetCurrent() || authN.GetContact().GetId() != targetId {
		t.Errorf("authorization = %v, want current target ( dc: 1, app_id: %s )", authN, linkAppId)
	}
}
