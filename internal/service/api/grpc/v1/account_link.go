package v1

import (
	"cmp"
	"net/http"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/webitel/im-account-service/internal/errors"
	"github.com/webitel/im-account-service/internal/model"
	"github.com/webitel/im-account-service/internal/service"
	"github.com/webitel/im-account-service/internal/service/auth"
	authpb "github.com/webitel/im-account-service/proto/gen/im/service/auth/v1"
	contactpb "github.com/webitel/im-account-service/proto/gen/im/service/contact/v1"
)

// ------------------------------- Identity Link ---------------------------------------- //

var (
	// app.clients.identity_link disabled or not configured
	ErrIdentityLinkDisabled = errors.Forbidden(
		errors.Status("IDENTITY_LINK_DISABLED"),
		errors.Message("messaging: identity link not allowed"),
	)

	// guest (source) Contact issuer not in app.clients.identity_link.issuers,
	// none configured, or the issuer of the authenticated (JWT) Contact
	ErrIdentityLinkIssuer = errors.Forbidden(
		errors.Status("IDENTITY_LINK_ISSUER_NOT_ALLOWED"),
		errors.Message("messaging: identity link of the guest issuer not allowed"),
	)

	// guest (source) Contact is a bot or Webitel user
	ErrIdentityLinkSource = errors.Forbidden(
		errors.Status("IDENTITY_LINK_SOURCE_NOT_ALLOWED"),
		errors.Message("messaging: identity link of the guest contact not allowed"),
	)

	// guest (source) Authorization of another App (Client), Device or Business (Domain)
	ErrIdentityLinkForeign = errors.Forbidden(
		errors.Status("IDENTITY_LINK_FOREIGN_SESSION"),
		errors.Message("messaging: guest authorization does not match the current client"),
	)

	// guest (source) Contact is the authenticated (target) Contact itself
	ErrIdentityLinkSelf = errors.BadRequest(
		errors.Status("IDENTITY_LINK_SAME_CONTACT"),
		errors.Message("messaging: guest and authenticated contacts are the same"),
	)

	// guest (source) Contact is already linked to another (target) Contact
	ErrIdentityLinkConflict = errors.New(
		errors.Code(http.StatusConflict),
		errors.Status("IDENTITY_ALREADY_LINKED"),
		errors.Message("messaging: guest identity already linked to another contact"),
	)

	// retry ( no guest_access_token ) without a link of the target Contact
	ErrIdentityLinkNotPending = errors.BadRequest(
		errors.Status("IDENTITY_LINK_NOT_PENDING"),
		errors.Message("messaging: guest_access_token required ; no pending identity link"),
	)
)

// linkGuestIdentity links the guest (source) Contact of the [req.guest_access_token]
// session to the authenticated (target) [rpc.Contact] of the customer JWT.
//
// Without [req.guest_access_token] (retry) the pending link of the target is returned.
func (api *AccountService) linkGuestIdentity(rpc *service.Context, req *authpb.LinkIdentityRequest) (*authpb.LinkIdentityResponse, error) {
	app := rpc.App
	if app == nil {
		return nil, auth.ErrClientRequired
	}

	scheme := app.Clients().IdentityLink()
	if scheme == nil {
		return nil, ErrIdentityLinkDisabled
	}

	target := rpc.Contact
	if target == nil || target.Id == "" {
		return nil, service.ErrAccountUnauthorized
	}

	token := strings.TrimSpace(req.GetGuestAccessToken())
	if token == "" {
		// retry: complete pending link with the JWT only
		return api.linkIdentityPending(rpc)
	}

	// region: Guest (source) Authentication
	guest, err := guestAuthorization(rpc, token)
	if err != nil {
		return nil, err
	}

	err = checkIdentityLink(scheme, rpc, guest)
	if err != nil {
		return nil, err
	}
	// endregion: Guest (source) Authentication

	source := guest.Contact
	session := guest.Session

	rpc.Debug("Link guest identity",
		"source.id", source.Id,
		"target.id", target.Id,
		"session.id", session.Id,
	)

	domainID, err := service.DomainID32(app.GetDc())
	if err != nil {
		return nil, err
	}

	// record (pending) link ; copies guest data into target gaps ; idempotent
	link, err := api.Service.LinkContacts(
		rpc.Context, &service.LinkContactsRequest{
			DomainId:  domainID,
			SourceId:  source.Id,
			TargetId:  target.Id,
			AppId:     app.ClientId(),
			SessionId: session.Id,
			DeviceId:  session.Device.Id,
		},
	)
	if err != nil {
		return nil, linkContactsError(err)
	}

	if link.GetTargetId() != "" && link.GetTargetId() != target.Id {
		// source linked to another target ; MUST be rejected by the contacts service
		return nil, ErrIdentityLinkConflict
	}

	// revoke guest (source) session ; idempotent
	err = api.Service.DelSession(rpc.Context, session)
	if err != nil {
		return nil, err
	}

	// notify: guest session(s) to disconnect ; cluster cache to invalidate
	_ = api.Service.PublishUpdate(
		&service.UpdateContactLinked{
			Source: authorizationFormProtoV1(session),
			Target: contactRefProtoV1(target),
		},
	)

	return linkIdentityResponse(rpc, source, link)
}

// linkIdentityPending returns the latest link of the authenticated (target) [rpc.Contact].
// Retry of the previously failed hand-over ; no guest proof available.
//
// PENDING   - already_linked: true, pending: true  ; hand-over to be retried
// COMPLETED - already_linked: true, pending: false ; nothing to do
// otherwise - (400) IDENTITY_LINK_NOT_PENDING
func (api *AccountService) linkIdentityPending(rpc *service.Context) (*authpb.LinkIdentityResponse, error) {
	dc := rpc.App.GetDc()
	target := rpc.Contact

	link, err := api.Service.GetContactLink(
		rpc.Context, dc, target.Id,
	)

	if status.Code(err) == codes.NotFound {
		link, err = nil, nil
	}

	if err != nil {
		return nil, err
	}

	switch link.GetState() {
	case contactpb.ContactLinkState_CONTACT_LINK_STATE_PENDING,
		contactpb.ContactLinkState_CONTACT_LINK_STATE_COMPLETED:
	case contactpb.ContactLinkState_CONTACT_LINK_STATE_UNSPECIFIED:
		link = nil // no link recorded
	default:
		link = nil // unknown state
	}

	if link.GetSourceId() == "" || link.GetTargetId() != target.Id {
		// nothing to retry
		return nil, ErrIdentityLinkNotPending
	}

	source, err := api.Service.GetContact(
		rpc.Context,
		service.FindContactDc(dc),
		service.FindContactId(link.GetSourceId()),
	)
	if err != nil {
		return nil, err
	}

	if source == nil {
		// source ( iss, sub ) required to complete the hand-over
		return nil, errors.NotFound(
			errors.Status("IDENTITY_LINK_SOURCE_NOT_FOUND"),
			errors.Message("messaging: linked guest contact( %s ) not found", link.GetSourceId()),
		)
	}

	res, err := linkIdentityResponse(rpc, source, link)
	if err != nil {
		return nil, err
	}
	// recorded by the previous request
	res.AlreadyLinked = true

	return res, nil
}

// guestAuthorization authenticates the guest (source) [token] session
// within the current [rpc] App (Client) and Device credentials.
func guestAuthorization(rpc *service.Context, token string) (*service.Context, error) {
	header := rpc.Header.Copy()
	// target JWT payload MUST NOT be propagated with the guest context
	header.Delete(service.XJwtPayloadHeader)
	header.Set(model.H2_X_Access_Token, token)

	var device model.Device
	if rpc.Device != nil {
		device = (*rpc.Device) // shallowcopy ; modified on authorization
	}

	guest := &service.Context{
		Id:      rpc.Id,
		Date:    rpc.Date,
		Logger:  rpc.Logger,
		Header:  header,
		Service: rpc.Service,
		Context: rpc.Context,
		// MUST match the guest session Authorization
		App:    rpc.App,
		Device: &device,
	}

	err := guest.Init(
		service.Authenticate{
			Require: true,
			Schemes: []service.AuthenticationScheme{
				// [im:] session [access_token] ONLY
				auth.TokenAuthentication{},
			},
		},
	)

	if err = cmp.Or(err, guest.Error); err != nil {
		return nil, err
	}

	if guest.Session == nil || guest.Contact == nil {
		return nil, auth.ErrTokenInvalid
	}

	guest.Dc = guest.Session.Dc

	return guest, nil
}

// checkIdentityLink verifies the guest (source) Authorization can be linked
// to the authenticated (target) [rpc] Contact under the App [scheme] policy.
func checkIdentityLink(scheme *model.IdentityLink, rpc, guest *service.Context) error {
	if scheme == nil {
		return ErrIdentityLinkDisabled
	}

	var (
		app     = rpc.App
		dc      = app.GetDc()
		target  = rpc.Contact
		source  = guest.Contact
		session = guest.Session
	)

	// same App (Client) ; same Device
	if session.AppId != app.ClientId() || source.App != app.ClientId() {
		return ErrIdentityLinkForeign
	}

	if rpc.Device == nil || rpc.Device.Id == "" || session.Device.Id != rpc.Device.Id {
		return ErrIdentityLinkForeign
	}

	// same Business (Domain)
	if session.Dc != dc || source.Dc != dc || target.Dc != dc {
		return ErrIdentityLinkForeign
	}

	// guest MUST be an end-user, NOT a bot or Webitel user
	if source.IsBot ||
		strings.EqualFold(source.Iss, model.IssuerWebitel) ||
		strings.EqualFold(source.Type, model.IssuerWebitel) {
		return ErrIdentityLinkSource
	}

	if source.Id == target.Id || (source.Iss == target.Iss && source.Sub == target.Sub) {
		return ErrIdentityLinkSelf
	}

	// guest issuer MUST be listed ; never the JWT login (target) issuer
	if !scheme.AllowIssuer(source.Iss, target.Iss) {
		return ErrIdentityLinkIssuer
	}

	// [ OK ]
	return nil
}

// linkContactsError maps the contacts service LinkContacts failure.
func linkContactsError(err error) error {
	if status.Code(err) == codes.AlreadyExists {
		// (409) source already linked to another target
		return ErrIdentityLinkConflict
	}

	return err
}

func linkIdentityResponse(rpc *service.Context, source *model.Contact, link *contactpb.ContactLink) (*authpb.LinkIdentityResponse, error) {
	// target (JWT) Authorization
	authN, err := currentAuthorizationProtoV1(rpc)
	if err != nil {
		return nil, err
	}

	// target (JWT) session MAY be NOT persisted ; ensure ( dc, app_id ) for the caller
	if authN.GetDc() < 1 {
		authN.Dc = rpc.App.GetDc()
	}

	if authN.GetAppId() == "" {
		authN.AppId = rpc.App.ClientId()
	}

	state := link.GetState()

	return &authpb.LinkIdentityResponse{
		Authorization: authN,
		Source:        contactProtoV1(source),
		Target:        contactProtoV1(rpc.Contact),
		// completed link was recorded before this request, by definition
		AlreadyLinked: link.GetAlreadyLinked() || (state == contactpb.ContactLinkState_CONTACT_LINK_STATE_COMPLETED),
		// hand-over (threads merge) is not completed yet
		Pending: (state == contactpb.ContactLinkState_CONTACT_LINK_STATE_PENDING),
	}, nil
}

// contactRefProtoV1 encodes the Contact reference with its display name only ;
// NO identity claims (email, phone etc.) published with the Updates.
func contactRefProtoV1(contact *model.Contact) *authpb.Contact {
	if contact == nil {
		return nil
	}

	return &authpb.Contact{
		Dc:       contact.Dc,
		Id:       contact.Id,
		Iss:      contact.Iss,
		Sub:      contact.Sub,
		App:      contact.App,
		Type:     contact.Type,
		Name:     contact.Name,
		ChatName: contact.ChatName,
	}
}
