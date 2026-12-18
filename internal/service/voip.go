package service

import (
	"cmp"
	"context"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/webitel/im-account-service/config"
	"github.com/webitel/im-account-service/internal/errors"
	"github.com/webitel/im-account-service/internal/model"
	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
	authpb "github.com/webitel/im-account-service/proto/gen/im/service/auth/v1"
)

// voipServiceFromConfig converts the base (service) calls configuration.
func voipServiceFromConfig(conf *config.VoipConfig) model.VoipService {

	srv := &adminpb.VoipService{
		Proxy:     nonEmpty(conf.Proxy),
		Registrar: conf.Registrar,
		Expires:   conf.Expires,
		WsUri:     conf.WsURI,
		Video:     wrapperspb.Bool(conf.Video),
	}

	if stun := nonEmpty(conf.STUN); len(stun) > 0 {
		srv.IceServers = append(srv.IceServers, &adminpb.VoipIceServer{
			Urls: stun,
		})
	}
	if turn := nonEmpty(conf.TURN); len(turn) > 0 {
		server := &adminpb.VoipIceServer{
			Urls: turn,
			Ttl:  int32(conf.TURNTTL / time.Second),
		}
		if conf.TURNSecret != "" {
			server.Credentials = &adminpb.VoipIceServer_Secret{
				Secret: []byte(conf.TURNSecret),
			}
		}
		srv.IceServers = append(srv.IceServers, server)
	}

	media := &adminpb.VoipMediaConfig{
		Codecs: nonEmpty(conf.Codecs),
	}
	switch strings.ToLower(conf.SRTP) {
	case "disabled":
		media.Srtp = adminpb.VoipSRTPMode_VOIP_SRTP_MODE_DISABLED
	case "optional":
		media.Srtp = adminpb.VoipSRTPMode_VOIP_SRTP_MODE_OPTIONAL
	case "mandatory":
		media.Srtp = adminpb.VoipSRTPMode_VOIP_SRTP_MODE_MANDATORY
	}
	for _, keying := range conf.SRTPKeying {
		switch strings.ToLower(strings.TrimSpace(keying)) {
		case "sdes":
			media.Keying = append(media.Keying, adminpb.VoipSRTPKeying_VOIP_SRTP_KEYING_SDES)
		case "dtls":
			media.Keying = append(media.Keying, adminpb.VoipSRTPKeying_VOIP_SRTP_KEYING_DTLS)
		}
	}
	if media.Srtp != adminpb.VoipSRTPMode_VOIP_SRTP_MODE_UNSPECIFIED ||
		len(media.Keying) > 0 || len(media.Codecs) > 0 {
		srv.Media = media
	}

	return model.VoipService{VoipService: srv, SecretTTL: conf.SecretTTL}
}

// nonEmpty returns trimmed non-empty values.
func nonEmpty(values []string) []string {
	var res []string
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			res = append(res, v)
		}
	}
	return res
}

// GetDomainName returns the business (domain) name ; cached.
func (c *Manager) GetDomainName(ctx context.Context, dc int64) (string, error) {
	if name, ok := c.domains.Load(dc); ok {
		return name.(string), nil
	}
	name, err := c.opts.Domains.GetDomainName(ctx, dc)
	if err != nil || name == "" {
		return name, err
	}
	c.domains.Store(dc, name)
	return name, nil
}

// VoipServiceAllowed reports whether the [rpc] authorization may use VoIP / SIP calls:
// get the VoipAccount (Authorization.voip) and register the VoIP PUSH (RegisterDevice.voip).
//
// Allowed ONLY for the external Contact (device) session, authorized either by:
//   - the [access_token] issued by THIS service, having the "voip" scope granted ;
//   - the external (App) JWT ; has no scope, so the App calls configuration decides.
//
// And calls are enabled (the App or base service configuration).
// Webitel users never: they have their own SIP settings.
//
// Returns nil if allowed ; otherwise the Forbidden reason.
func (c *Manager) VoipServiceAllowed(rpc *Context) error {

	session := rpc.Session
	if session == nil || session.Device.Id == "" ||
		session.Contact == nil || session.Contact.Id == "" ||
		// [NOTE]: case-insensitive on purpose, though issuers are case-sensitive (RFC 7519):
		// a deny check, so folding only rejects more, never grants ; see model.isReservedIssuer
		strings.EqualFold(session.Contact.Iss, model.IssuerWebitel) {
		// NOT an external Contact (device) session ; e.g.: Webitel user
		return errors.Forbidden(
			errors.Status("VOIP_NOT_SUPPORTED"),
			errors.Message("voip: not supported for this authorization"),
		)
	}

	if grant := session.Grant; grant != nil {
		// [access_token] ; "voip" scope REQUIRED
		if !model.HasScope(grant.Scope, model.ScopeVoip) {
			return errors.Forbidden(
				errors.Status("VOIP_SCOPE_REQUIRED"),
				errors.Message("voip: scope required"),
			)
		}
	} else if rpc.App == nil {
		// external JWT ; App REQUIRED
		return errors.Forbidden(
			errors.Status("VOIP_NOT_SUPPORTED"),
			errors.Message("voip: not supported for this authorization"),
		)
	}

	if !model.IsVoipServiceEnabled(c.appVoipService(rpc)) {
		return errors.Forbidden(
			errors.Status("VOIP_DISABLED"),
			errors.Message("voip: calls disabled"),
		)
	}

	return nil
}

// appVoipService selects the calls configuration: the App, if any, over the base (service) one.
func (c *Manager) appVoipService(rpc *Context) *adminpb.VoipService {
	var appVoip *adminpb.VoipService
	if app := rpc.App; app != nil {
		appVoip = app.Proto().GetService().GetVoip()
	}
	return model.SelectVoipService(c.opts.Voip.VoipService, appVoip)
}

// GetVoipAccount issues the VoIP / SIP VoipAccount for the [rpc] session Authorization.
//
// Issued ONLY if [VoipServiceAllowed].
//
// Issues (rotates) the SIP credentials of the session (device) when needed,
// creating the session if not yet persisted (JWT).
// Returns nil (no error) if not allowed.
func (c *Manager) GetVoipAccount(rpc *Context) (*authpb.VoipAccount, error) {

	if c.VoipServiceAllowed(rpc) != nil {
		return nil, nil
	}

	session := rpc.Session
	service := c.appVoipService(rpc)

	realm, err := c.GetDomainName(rpc.Context, session.Dc)
	if err != nil {
		return nil, err
	}
	if realm == "" {
		return nil, nil // unknown domain
	}

	// SIP credentials (auth_id + secret) ; issue / rotate
	now := rpc.Date
	if now.IsZero() {
		now = time.Now()
	}
	ttl := cmp.Or(c.opts.Voip.SecretTTL, model.DefaultVoipCredentialsTTL)
	if session.Voip.NeedsRotation(now, ttl) {
		secret, err := model.NewVoipCredentials(now, ttl)
		if err != nil {
			return nil, err
		}
		prev := session.Voip
		session.Voip = secret
		err = c.opts.Sessions.SetVoipCredentials(rpc.Context, session)
		if err != nil {
			session.Voip = prev
			return nil, err
		}
	}

	var displayName string
	if contact := rpc.Contact; contact != nil {
		displayName = contact.Name
	}

	return model.NewVoipAccount(model.VoipAccountRequest{
		Date:        now,
		Realm:       realm,
		AuthId:      session.Voip.AuthId,
		Secret:      session.Voip.Secret,
		ContactId:   session.Contact.Id,
		DisplayName: displayName,
		Service:     service,
	}), nil
}
