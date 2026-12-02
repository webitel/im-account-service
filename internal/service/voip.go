package service

import (
	"cmp"
	"context"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/webitel/im-account-service/config"
	"github.com/webitel/im-account-service/internal/model"
	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
	authpb "github.com/webitel/im-account-service/proto/gen/im/service/auth/v1"
)

// voipSettingsFromConfig converts the base (service) calls configuration.
func voipSettingsFromConfig(conf *config.VoipConfig) model.VoipSettings {

	settings := &adminpb.VoipService{
		Proxy:     nonEmpty(conf.Proxy),
		Registrar: conf.Registrar,
		Expires:   conf.Expires,
		WsUri:     conf.WsURI,
		Video:     wrapperspb.Bool(conf.Video),
	}

	if stun := nonEmpty(conf.STUN); len(stun) > 0 {
		settings.IceServers = append(settings.IceServers, &adminpb.VoipIceServer{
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
		settings.IceServers = append(settings.IceServers, server)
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
		settings.Media = media
	}

	return model.VoipSettings{VoipService: settings, SecretTTL: conf.SecretTTL}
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

// GetVoipAccount issues the VoIP / SIP VoipAccount for the [rpc] session Authorization.
//
// Issued ONLY for the external Contacts, authorized either by:
//   - the [access_token] issued by THIS service, having the "voip" scope granted ;
//   - the external (App) JWT ; calls enabled for the App are enough.
//
// Webitel users never get one: they have their own SIP settings.
//
// Issues (rotates) the SIP secret of the session (device) when needed,
// creating the session if not yet persisted (JWT).
// Returns nil (no error) if not applicable or calls are disabled.
func (c *Manager) GetVoipAccount(rpc *Context) (*authpb.VoipAccount, error) {

	session := rpc.Session
	if session == nil || session.Device.Id == "" ||
		session.Contact == nil || session.Contact.Id == "" ||
		strings.EqualFold(session.Contact.Iss, model.WebitelIssuer) {
		// NOT an external Contact (device) session ; e.g.: Webitel user
		return nil, nil
	}

	if grant := session.Grant; grant != nil {
		// [access_token] ; "voip" scope REQUIRED
		if !hasScope(grant.Scope, model.ScopeVoip) {
			return nil, nil
		}
	} else if rpc.App == nil {
		// external JWT ; App REQUIRED
		return nil, nil
	}

	var appVoip *adminpb.VoipService
	if app := rpc.App; app != nil {
		appVoip = app.Proto().GetService().GetVoip()
	}

	settings := model.SelectVoipService(c.opts.Voip.VoipService, appVoip)
	if !model.VoipEnabled(settings) {
		return nil, nil
	}

	realm, err := c.GetDomainName(rpc.Context, session.Dc)
	if err != nil {
		return nil, err
	}
	if realm == "" {
		return nil, nil // unknown domain
	}

	// SIP secret (password) ; issue / rotate
	now := rpc.Date
	if now.IsZero() {
		now = time.Now()
	}
	ttl := cmp.Or(c.opts.Voip.SecretTTL, model.DefaultVoipSecretTTL)
	if session.Voip.NeedsRotation(now, ttl) {
		secret, err := model.NewVoipSecret(now, ttl)
		if err != nil {
			return nil, err
		}
		prev := session.Voip
		session.Voip = secret
		err = c.opts.Sessions.SetVoipSecret(rpc.Context, session)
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
		Settings:    settings,
		Realm:       realm,
		ContactId:   session.Contact.Id,
		DeviceId:    session.Device.Id,
		Secret:      session.Voip.Secret,
		DisplayName: displayName,
		Now:         now,
	}), nil
}

func hasScope(scope []string, want string) bool {
	for _, s := range scope {
		if strings.EqualFold(strings.TrimSpace(s), want) {
			return true
		}
	}
	return false
}
