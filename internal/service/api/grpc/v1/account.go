package v1

import (
	"cmp"
	"context"
	"log/slog"
	"net"
	neturl "net/url"

	"github.com/google/uuid"
	// v1 "github.com/webitel/im-account-service/gen/auth/v1"
	"github.com/webitel/im-account-service/infra/log/slogx"
	grpcsrv "github.com/webitel/im-account-service/infra/server/grpc"
	"github.com/webitel/im-account-service/internal/errors"
	"github.com/webitel/im-account-service/internal/model"
	"github.com/webitel/im-account-service/internal/service"
	"github.com/webitel/im-account-service/internal/service/auth"
	"github.com/webitel/im-account-service/internal/store"
	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
	v1 "github.com/webitel/im-account-service/proto/gen/im/service/auth/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

var _ v1.AccountServer = &AccountService{}

type AccountService struct {
	v1.UnimplementedAccountServer

	Service *service.Manager
}

func NewAccountService(manager *service.Manager) *AccountService {
	return &AccountService{Service: manager}
}

func RegisterAccountService(server *grpcsrv.Server, handler *AccountService) {
	v1.RegisterAccountServer(server.Server, handler)
}

// func (*AccountService) mustEmbedUnimplementedAccountServer() {}

// ------------------------------- [API] v1 ---------------------------------------- //

// Access Token Request
func (api *AccountService) Token(ctx context.Context, req *v1.TokenRequest) (*v1.Authorization, error) {

	switch req.GetGrantType().(type) {
	// case *v1.TokenRequest_RefreshToken:
	// 	{
	// 		_ = creds.RefreshToken
	// 	}
	case *v1.TokenRequest_Identity:
		{
			// External (Identity) Contact Login
			rpc, err := api.GrantTokenForUserIdentity(ctx, req)
			if err != nil {
				return nil, err
			}
			// granted := session.Grant
			// return &v1.AccessToken{
			// 	TokenType:    session.Grant.Type,
			// 	AccessToken:  session.Grant.Token,
			// 	RefreshToken: session.Grant.Refresh,
			// 	ExpiresIn:    0,
			// 	Scope:        session.Grant.Scope,
			// 	State:        req.GetState(),
			// }, nil
			session := rpc.Session
			contact := rpc.Contact
			// VoIP / SIP account ; "voip" scope granted
			voip, err := api.Service.GetVoipAccount(rpc)
			if err != nil {
				return nil, err
			}
			return &v1.Authorization{
				Dc:    session.Dc,
				Id:    session.Id,
				Date:  model.Timestamp.Time(session.Date),
				Name:  session.Name,
				AppId: session.AppId,
				Device: &v1.Device{
					Id: session.Device.Id,
					// Ip: session.Device.IP().String(),
					Ip: session.IP.String(),
					App: &v1.UserAgent{
						Name:      session.Device.App.Name,
						Version:   session.Device.App.Version,
						Os:        session.Device.App.OS,
						OsVersion: session.Device.App.OSVersion,
						Device:    session.Device.App.Device,
						Mobile:    session.Device.App.Mobile,
						Tablet:    session.Device.App.Tablet,
						Desktop:   session.Device.App.Desktop,
						Bot:       session.Device.App.Bot,
						String_:   session.Device.App.String,
					},
					Push: session.Device.Push, // session.Device.Push.GetToken() != nil,
					Voip: session.Device.Voip,
				},
				Contact: &v1.Contact{
					Dc:                  contact.Dc,
					Id:                  contact.Id,
					Iss:                 contact.Iss,
					Sub:                 contact.Sub,
					App:                 contact.App,
					Type:                contact.Type,
					Name:                contact.Name,
					ChatName:            contact.ChatName,
					GivenName:           contact.GivenName,
					MiddleName:          contact.MiddleName,
					FamilyName:          contact.FamilyName,
					Username:            contact.Username,
					Birthdate:           contact.Birthdate,
					Zoneinfo:            contact.Zoneinfo,
					Profile:             contact.Profile,
					Picture:             contact.Picture,
					Gender:              contact.Gender,
					Locale:              contact.Locale,
					Email:               contact.Email,
					EmailVerified:       contact.EmailVerified,
					PhoneNumber:         contact.PhoneNumber,
					PhoneNumberVerified: contact.PhoneNumberVerified,
					Metadata:            nil, // &structpb.Struct{},
					CreatedAt:           model.Timestamp.Time(contact.CreatedAt),
					UpdatedAt:           0,
					DeletedAt:           0,
				},
				Token: &v1.AccessToken{
					TokenType:    session.Grant.Type,
					AccessToken:  (auth.SessionTokenPrefix + session.Grant.Token),
					RefreshToken: session.Grant.Refresh,
					ExpiresIn:    0, // session.Grant.Expires,
					Scope:        session.Grant.Scope,
					State:        req.GetState(),
				},
				Current: true,
				Voip:    voip,
			}, nil
		}
	// case *v1.TokenRequest_Code:
	// 	{
	// 		_ = creds.Code
	// 	}
	default:
		{
			return nil, errors.BadRequest(
				errors.Status("BAD_REQUEST"),
				errors.Message("messaging: invalid [grant_type] request option"),
			)
		}
	}

	// return api.UnimplementedAccountServer.Token(ctx, req)
}

// Logout Device Request
func (api *AccountService) Logout(ctx context.Context, req *v1.LogoutRequest) (*v1.LogoutResponse, error) {

	// Authorization
	rpc, err := api.Service.GetContext(
		// RPC Operation Context
		ctx, service.Authenticate{
			Require: true,
			Schemes: []service.AuthenticationScheme{
				auth.TokenAuthentication{},
				auth.JWTokenAuthentication{},
				auth.WebitelAuthentication{
					Client: api.Service.Options().Webitel,
				},
			},
		},
	)

	// Authorized ?
	if err = cmp.Or(err, rpc.Error); err != nil {
		return nil, err
	}

	// switch authN := rpc.Auth.(type) {
	// // IM (internal) session !
	// case *model.AccessToken:
	// 	{
	// 		sessions := api.srv.Options().Sessions
	// 		err := sessions.Delete(rpc.Context, authN.Id.String())
	// 		if err != nil {
	// 			// something went wrong
	// 			return nil, err
	// 		}
	// 		// [ OK ]
	// 		return &v1.LogoutResponse{}, nil
	// 	}
	// // What abount Webitel -or- JWT authorizations ?
	// }

	// // Session Authorized ?
	// session := rpc.Session
	// if session == nil || session.Id == "" {
	// 	// Not (internal) session authorization ! Not supported !
	// 	// No (internal) session track found ! Skip ..
	// 	return &v1.LogoutResponse{}, nil
	// }

	// Remove (cached) session Authorization ..
	err = rpc.Service.DelSession(
		rpc.Context, rpc.Session,
	)
	if err != nil {
		// something went wrong
		return nil, err
	}

	session := rpc.Session
	if session != nil && session.Id != "" && (session.Device.Push.GetToken() != nil || session.Device.Voip.GetToken() != nil) {
		_ = api.Service.PublishUpdate(
			&service.UpdateDeviceLogout{
				Authorization: authorizationFormProtoV1(session),
			},
		)
	}
	// [ OK ]
	return &v1.LogoutResponse{}, nil
	// return api.UnimplementedAccountServer.Logout(ctx, req)
}

// Inspect [Authorization] Request
func (api *AccountService) Inspect(ctx context.Context, req *v1.InspectRequest) (*v1.Authorization, error) {

	// region: Authentication
	rpc, err := api.Service.GetContext(
		// RPC Operation Context
		ctx, service.Authenticate{
			Require: true,
			Schemes: []service.AuthenticationScheme{
				auth.TokenAuthentication{},
				auth.JWTokenAuthentication{},
				auth.WebitelAuthentication{
					Client: api.Service.Options().Webitel,
				},
			},
		},
	)

	if err = cmp.Or(err, rpc.Error); err != nil {
		return nil, err
	}

	// if rpc.Auth == nil {
	// 	// UNAUTHORIZED
	// 	return nil, handler.ErrAccountUnauthorized
	// }

	rpc.Debug("Inspect Authorization")

	// VoIP / SIP account ; external Contact session ([access_token] with "voip" scope, or App JWT)
	// [NOTE]: MAY persist the (JWT) session ; so goes first, to encode its [id]
	voip, err := api.Service.GetVoipAccount(rpc)
	if err != nil {
		return nil, err
	}

	// encode: v1
	authN, err := currentAuthorizationProtoV1(rpc)
	if err != nil {
		return nil, err
	}
	authN.Voip = voip

	return authN, nil
	// return api.UnimplementedAccountServer.Inspect(ctx, req)
}

// Link anonymous (guest) identity to the authenticated (JWT) Contact
func (api *AccountService) LinkIdentity(ctx context.Context, req *v1.LinkIdentityRequest) (*v1.LinkIdentityResponse, error) {
	// region: Authentication
	// Target: customer JWT, verified by the App JWKs ; NO (internal) session token accepted
	rpc, err := api.Service.GetContext(
		// RPC Operation Context
		ctx,
		// [X-Webitel-Device] REQUIRED
		auth.DeviceAuthentication{
			Require: true,
		},
		// [X-Webitel-Client] REQUIRED
		auth.ClientAuthentication{
			Require: true,
		},
		// [X-Webitel-Access] REQUIRED ; JWT
		service.Authenticate{
			Require: true,
			Schemes: []service.AuthenticationScheme{
				auth.JWTokenAuthentication{},
			},
		},
	)

	if err = cmp.Or(err, rpc.Error); err != nil {
		return nil, err
	}
	// endregion: Authentication

	return api.linkGuestIdentity(rpc, req)
}

// Register device to receive PUSH notifications
func (api *AccountService) RegisterDevice(ctx context.Context, req *v1.RegisterDeviceRequest) (*v1.RegisterDeviceResponse, error) {

	// region: Request Validation
	// [push] and [voip] subscriptions are independent ; at least one REQUIRED
	if req.GetPush() == nil && req.GetVoip() == nil {
		return nil, errors.BadRequest(
			errors.Status("TOKEN_REQUIRED"),
			errors.Message("register: PUSH.(token) required"),
		)
	}
	if req.GetPush() != nil && !isValidPushToken(req.GetPush()) {
		return nil, errors.BadRequest(
			errors.Status("TOKEN_REQUIRED"),
			errors.Message("register: PUSH.(token) required"),
		)
	}
	if voip := req.GetVoip(); voip != nil {
		if !isValidPushToken(voip) {
			return nil, errors.BadRequest(
				errors.Status("TOKEN_REQUIRED"),
				errors.Message("register: VoIP.(token) required"),
			)
		}

		if voip.GetWeb() != nil || voip.GetWebProxyToken() != "" {
			return nil, errors.BadRequest(
				errors.Status("VOIP_TOKEN_INVALID"),
				errors.Message("register: VoIP.(web) PUSH not supported"),
			)
		}
	}
	// endregion: Request Validation

	// JWT      ; (external: App)             ; NO (internal) session to attach PUSH token  =((
	// Webitel  ; Contact{ type: "webitel" }  ; NO (internal) session to attach PUSH token  =((
	// Session                                ; OK

	// region: Authentication
	rpc, err := api.Service.GetContext(
		// RPC Operation Context
		ctx,
		// [X-Webitel-Device] REQUIRED
		auth.DeviceAuthentication{
			Require: true,
		},
		// [X-Webitel-Access] REQUIRED
		service.Authenticate{
			Require: true,
			Schemes: []service.AuthenticationScheme{
				auth.TokenAuthentication{},
				auth.JWTokenAuthentication{},
				auth.WebitelAuthentication{
					Client: api.Service.Options().Webitel,
				},
			},
		},
	)

	if err = cmp.Or(err, rpc.Error); err != nil {
		return nil, err
	}

	// if rpc.Auth == nil {
	// 	// UNAUTHORIZED
	// 	return nil, handler.ErrAccountUnauthorized
	// }

	var pushClient *adminpb.PUSHServiceClient
	if app := rpc.App; app != nil {
		pushClient = app.Proto().GetService().GetPushService()
	} // else { .. Webitel end-User authorization .. }

	if err = checkPushServiceClient(pushClient, req.GetPush()); err != nil {
		return nil, err
	}

	if req.GetVoip() != nil {
		// VoIP PUSH (incoming calls) ; same rules as the VoipAccount (Authorization.voip):
		// [access_token] with "voip" scope or App JWT, calls enabled ; never Webitel users.
		if err = api.Service.VoipServiceAllowed(rpc); err != nil {
			return nil, err
		}
		if err = checkPushServiceClient(pushClient, req.GetVoip()); err != nil {
			return nil, err
		}
	}

	// // PERFORM: register for current session
	// repo := api.Service.Options().Sessions
	// err = repo.RegisterDevice(store.RegisterDeviceRequest{
	// 	Token:         req.Push,
	// 	Context:       rpc.Context,
	// 	Authorization: rpc.Session,
	// 	OtherUids:     nil,
	// })

	// if err != nil {
	// 	return nil, err
	// }
	// // session.(Authorization).PUSH changed ; reload on demand ...
	// _ = api.Service.DelCache(rpc.Session)

	_, err = api.Service.RegisterDevice(store.RegisterDeviceRequest{
		Push:          req.GetPush(),
		Voip:          req.GetVoip(),
		Context:       rpc.Context,
		Authorization: rpc.Session,
		OtherUids:     nil,
	})

	if err != nil {
		return nil, err
	}

	_ = api.Service.PublishUpdate(
		&service.UpdateDeviceRegister{
			Authorization: authorizationFormProtoV1(rpc.Session),
		},
	)

	return &v1.RegisterDeviceResponse{}, nil
	// return api.UnimplementedAccountServer.RegisterDevice(ctx, req)
}

// Deletes a device by its token, stops sending PUSH-notifications to it.
func (api *AccountService) UnregisterDevice(ctx context.Context, req *v1.UnregisterDeviceRequest) (*v1.UnregisterDeviceResponse, error) {

	// region: Request Validation
	// REQUIRE: current PUSH and/or VoIP token(s) to deregister
	ok := (req.GetPush() != nil || req.GetVoip() != nil)
	if req.GetPush() != nil && !isValidPushToken(req.GetPush()) {
		ok = false
	}
	if req.GetVoip() != nil && !isValidPushToken(req.GetVoip()) {
		ok = false
	}

	if !ok {
		return nil, errors.BadRequest(
			errors.Message("unregister: PUSH token required"),
		)
	}
	// endregion: Request Validation

	// JWT      ; (external: App)             ; NO (internal) session to attach PUSH token  =((
	// Webitel  ; Contact{ type: "webitel" }  ; NO (internal) session to attach PUSH token  =((
	// Session                                ; OK

	// region: Authentication
	rpc, err := api.Service.GetContext(
		// RPC Operation Context
		ctx,
		// [X-Webitel-Device] REQUIRED
		auth.DeviceAuthentication{
			Require: true,
		},
		// [X-Webitel-Access] REQUIRED
		service.Authenticate{
			Require: true,
			Schemes: []service.AuthenticationScheme{
				auth.TokenAuthentication{},
				auth.JWTokenAuthentication{},
				auth.WebitelAuthentication{
					Client: api.Service.Options().Webitel,
				},
			},
		},
	)

	if err = cmp.Or(err, rpc.Error); err != nil {
		return nil, err
	}

	// if rpc.Auth == nil {
	// 	// UNAUTHORIZED
	// 	return nil, handler.ErrAccountUnauthorized
	// }

	// app := rpc.App
	// service := app.Proto().GetService().GetPushService()
	// switch req.Push.Token.(type) {
	// case *v1.PUSHSubscription_Fcm:
	// 	{
	// 		if service.GetFcm() == nil {
	// 			// not supported
	// 		}
	// 	}
	// case *v1.PUSHSubscription_Apn:
	// 	{
	// 		if service.GetApn() == nil {
	// 			// not supported
	// 		}
	// 	}
	// case *v1.PUSHSubscription_Web:
	// 	{
	// 		// TODO
	// 	}
	// default:
	// }

	// // PERFORM: deregister for current session
	// repo := api.Service.Options().Sessions
	// err = repo.UnregisterDevice(store.UnregisterDeviceRequest{
	// 	Token:     req.Push,
	// 	Context:   rpc.Context,
	// 	OtherUids: nil,
	// 	// SessionId: rpc.Session.Id,
	// 	Authorization: rpc.Session,
	// })

	// if err != nil {
	// 	return nil, err
	// }

	// Client (Device) need to know its latest token registration !
	if req.GetPush() != nil && !proto.Equal(req.GetPush(), rpc.Session.Device.Push) {
		return nil, errors.BadRequest(
			errors.Status("BAD_TOKEN"),
			errors.Message("unregister: invalid PUSH token"),
		)
	}
	if req.GetVoip() != nil && !proto.Equal(req.GetVoip(), rpc.Session.Device.Voip) {
		return nil, errors.BadRequest(
			errors.Status("BAD_TOKEN"),
			errors.Message("unregister: invalid VoIP token"),
		)
	}

	// // session.(Authorization).PUSH changed ; reload on demand ...
	// _ = api.Service.DelCache(rpc.Session)

	_, err = api.Service.UnregisterDevice(store.UnregisterDeviceRequest{
		Push:          req.GetPush(),
		Voip:          req.GetVoip(),
		Context:       rpc.Context,
		OtherUids:     nil,
		Authorization: rpc.Session,
	})

	if err != nil {
		return nil, err
	}

	_ = api.Service.PublishUpdate(
		&service.UpdateDeviceUnregister{
			Authorization: authorizationFormProtoV1(rpc.Session),
		},
	)

	return &v1.UnregisterDeviceResponse{}, nil
	// return api.UnimplementedAccountServer.UnregisterDevice(ctx, req)
}

// // Get logged-in session(s)
// // https://core.telegram.org/method/account.getAuthorizations
// func (api *AccountService) GetSessions(ctx context.Context, req *v1.GetSessionRequest) (*v1.SessionList, error) {
// 	return api.UnimplementedAccountServer.GetSessions(ctx, req)
// }

// Get logged-in session(s)
// https://core.telegram.org/method/account.getAuthorizations
func (api *AccountService) GetAuthorizations(ctx context.Context, req *v1.GetAuthorizationRequest) (*v1.AuthorizationList, error) {

	// TODO: OPTIONAL Authorization
	rpc, err := api.Service.GetContext(
		// RPC Operation Context
		ctx,
		// [X-Webitel-Access] REQUIRED
		service.Authenticate{
			Require: false,
			Schemes: []service.AuthenticationScheme{
				auth.TokenAuthentication{},
				auth.JWTokenAuthentication{},
				auth.WebitelAuthentication{
					Client: api.Service.Options().Webitel,
				},
			},
		},
	)

	lookup := store.ListSessionRequest{
		Context: ctx,
		Page:    max(int(req.GetPage()), 0),
		Size:    max(int(req.GetSize()), 0),

		Dc:        max(req.GetDc(), 0),
		Id:        req.GetId(),
		AppId:     req.GetAppId(),
		Token:     "", // req.GetToken(),
		DeviceId:  req.GetDeviceId(),
		ContactId: nil,
	}

	if input := req.GetPush(); input != nil {
		value := input.Value
		lookup.PushToken = &value
	}
	if input := req.GetVoip(); input != nil {
		value := input.Value
		lookup.VoipToken = &value
	}

	if req.GetContact().GetInput() != nil {
		switch input := req.GetContact().GetInput().(type) {
		case *v1.InputContact_Id:
			{
				lookup.ContactId = &model.ContactId{
					Id: input.Id,
				}
			}
		case *v1.InputContact_Source:
			{
				lookup.ContactId = &model.ContactId{
					Iss: input.Source.GetIss(),
					Sub: input.Source.GetSub(),
				}
			}
		default:
			{
				return nil, errors.BadRequest(
					errors.Message("authorization: invalid [contact] request option"),
				)
			}
		}
	}

	repo := api.Service.Options().Sessions
	list, err := repo.Search(lookup)
	if err != nil {
		return nil, err
	}

	size := len(list.Data)
	res := &v1.AuthorizationList{
		Data: make([]*v1.Authorization, 0, size),
		Page: max(req.GetPage(), 1),
		Next: (list.Next != nil),
	}

	var currentId string
	if rpc.Session != nil {
		currentId = rpc.Session.Id
	}

	for _, session := range list.Data {
		row := authorizationFormProtoV1(session)
		row.Current = (currentId != "" && row.Id == currentId)
		res.Data = append(res.Data, row)
	}

	return res, nil
	// return api.UnimplementedAccountServer.GetAuthorizations(ctx, req)
}

// ------------------------------- Authentication ---------------------------------------- //

func netIPstring(ip net.IP) string {
	if len(ip) == 0 {
		return ""
	}
	return ip.String()
}

func currentAuthorizationProtoV1(rpc *service.Context) (*v1.Authorization, error) {

	authN := &v1.Authorization{
		Current:     true,
		Permissions: rpc.Permissions,
	}

	session := rpc.Session
	if session != nil {

		authN.Dc = session.Dc
		authN.Id = session.Id
		authN.Date = model.Timestamp.Time(session.Date)
		authN.Name = session.Name
		authN.AppId = session.AppId

		device := &session.Device
		authN.Device = &v1.Device{
			Id:   device.Id,
			Ip:   netIPstring(device.IP()),
			Push: device.Push,
			Voip: device.Voip,
		}

		if agent := &device.App; agent.String != "" {
			authN.Device.App = &v1.UserAgent{
				Name:      agent.Name,
				Version:   agent.Version,
				Os:        agent.OS,
				OsVersion: agent.OSVersion,
				Device:    agent.Device,
				Mobile:    agent.Mobile,
				Tablet:    agent.Mobile,
				Desktop:   agent.Desktop,
				Bot:       agent.Bot,
				String_:   agent.String,
			}
		}

		if contact := session.Contact; contact != nil {
			authN.Contact = &v1.Contact{
				Dc:  contact.Dc, // == session.Dc
				Id:  contact.Id,
				Iss: contact.Iss,
				Sub: contact.Sub,
			}
			// authN.Contact = &v1.Identity{
			// 	Iss: contact.Iss,
			// 	Sub: contact.Sub,
			// }
		}

	}

	// current (latest) device from request
	if device := rpc.Device; device != nil {

		authN.Device = &v1.Device{
			Id:   cmp.Or(device.Id, authN.Device.GetId()),
			Ip:   netIPstring(device.IP()),
			Push: cmp.Or(device.Push, authN.Device.GetPush()),
			Voip: cmp.Or(device.Voip, authN.Device.GetVoip()),
		}

		if agent := &device.App; agent.String != "" {
			authN.Device.App = &v1.UserAgent{
				Name:      agent.Name,
				Version:   agent.Version,
				Os:        agent.OS,
				OsVersion: agent.OSVersion,
				Device:    agent.Device,
				Mobile:    agent.Mobile,
				Tablet:    agent.Mobile,
				Desktop:   agent.Desktop,
				Bot:       agent.Bot,
				String_:   agent.String,
			}
		}

	}

	// current (latest) contact info
	if contact := rpc.Contact; contact != nil {
		authN.Contact = contactProtoV1(contact)
	}

	return authN, nil
}

// contactProtoV1 encodes the Contact profile ; full (latest) info
func contactProtoV1(contact *model.Contact) *v1.Contact {
	if contact == nil {
		return nil
	}

	var metadata *structpb.Struct
	if len(contact.Metadata) > 0 {
		metadata, _ = structpb.NewStruct(contact.Metadata)
	}

	return &v1.Contact{
		Dc:                  contact.Dc,
		Id:                  contact.Id,
		Iss:                 contact.Iss,
		Sub:                 contact.Sub,
		App:                 contact.App,
		Type:                contact.Type,
		Name:                contact.Name,
		ChatName:            contact.ChatName,
		GivenName:           contact.GivenName,
		MiddleName:          contact.MiddleName,
		FamilyName:          contact.FamilyName,
		Username:            contact.Username,
		Birthdate:           contact.Birthdate,
		Zoneinfo:            contact.Zoneinfo,
		Profile:             contact.Profile,
		Picture:             contact.Picture,
		Gender:              contact.Gender,
		Locale:              contact.Locale,
		Email:               contact.Email,
		EmailVerified:       contact.EmailVerified,
		PhoneNumber:         contact.PhoneNumber,
		PhoneNumberVerified: contact.PhoneNumberVerified,
		Metadata:            metadata,
		CreatedAt:           model.Timestamp.Time(contact.CreatedAt),
		UpdatedAt:           0,
		DeletedAt:           0,
	}
}

func authorizationFormProtoV1(src *model.Authorization) *v1.Authorization {

	if src == nil {
		return nil
	}

	dst := &v1.Authorization{
		Dc:      src.Dc,
		Id:      src.Id,
		Date:    model.Timestamp.Time(src.Date),
		Name:    src.Name,
		AppId:   src.AppId,
		Device:  nil, // &v1.Device{},
		Contact: nil, // &v1.Contact{},
		Token:   nil, // &v1.AccessToken{},
		Current: false,
	}

	// dst.Dc = src.Dc
	// dst.Id = src.Id
	// dst.Date = model.Timestamp.Time(src.Date)
	// dst.Name = src.Name
	// dst.AppId = src.AppId

	device := &src.Device
	dst.Device = &v1.Device{
		Id:   device.Id,
		Ip:   netIPstring(device.IP()),
		Push: device.Push,
		Voip: device.Voip,
	}

	if agent := &device.App; agent.String != "" {
		dst.Device.App = &v1.UserAgent{
			Name:      agent.Name,
			Version:   agent.Version,
			Os:        agent.OS,
			OsVersion: agent.OSVersion,
			Device:    agent.Device,
			Mobile:    agent.Mobile,
			Tablet:    agent.Mobile,
			Desktop:   agent.Desktop,
			Bot:       agent.Bot,
			String_:   agent.String,
		}
	}

	if contact := src.Contact; contact != nil {
		dst.Contact = &v1.Contact{
			Dc:  contact.Dc, // == session.Dc
			Id:  contact.Id,
			Iss: contact.Iss,
			Sub: contact.Sub,
		}
		// authN.Contact = &v1.Identity{
		// 	Iss: contact.Iss,
		// 	Sub: contact.Sub,
		// }
	}

	return dst
}

func (api *AccountService) GrantTokenForUserIdentity(ctx context.Context, req *v1.TokenRequest) (*service.Context, error) {

	idtoken := req.GetIdentity()
	if idtoken == nil {
		return nil, errors.BadRequest(
			errors.Message("identity: required but missing"),
		)
	}
	// [Verify]:
	// ! REQUIRE: iss, sub, name
	// ? app.Contacts.Issuer == idToken.Iss
	contact := &model.Contact{
		// Dc:                  app.GetDc(),
		Iss:                 idtoken.Iss,
		Sub:                 idtoken.Sub,
		Type:                "", // unknown yet !
		Name:                idtoken.Name,
		GivenName:           idtoken.GivenName,
		MiddleName:          idtoken.MiddleName,
		FamilyName:          idtoken.FamilyName,
		Birthdate:           idtoken.Birthdate,
		Zoneinfo:            idtoken.Zoneinfo,
		Profile:             idtoken.Profile,
		Picture:             idtoken.Picture,
		Gender:              idtoken.Gender,
		Locale:              idtoken.Locale,
		Email:               idtoken.Email,
		EmailVerified:       idtoken.EmailVerified,
		PhoneNumber:         idtoken.PhoneNumber,
		PhoneNumberVerified: idtoken.PhoneNumberVerified,
		Metadata:            idtoken.Metadata.AsMap(),
		// CreatedAt:           time.Time{},
		// UpdatedAt:           &time.Time{},
		// DeletedAt:           &time.Time{},
	}

	rpc, err := api.Service.GetContext(
		// RPC Operation Context
		ctx,
		// [X-Webitel-Device] REQUIRED
		auth.DeviceAuthentication{
			Require: true,
		},
		// [X-Webitel-Client] REQUIRED
		auth.ClientAuthentication{
			Require: true,
			Hint: []string{
				req.GetClientId(),
			},
		},
		// [X-Webitel-Access] OPTIONAL
		//
		// Used as a [hint] to identify previous (device) session
		// [NOTE]: ( device + contact ) = UNIQUE
		// [NOTE]: ( device + app ) = NOT UNIQUE
		// [TODO]: DO NOT verify internal token validity ; just load if found
		//
		service.Authenticate{
			Hint:    true,
			Require: false,
			Schemes: []service.AuthenticationScheme{
				auth.TokenAuthentication{},
				auth.JWTokenAuthentication{},
				auth.WebitelAuthentication{
					Client: api.Service.Options().Webitel,
				},
			},
		},
	)

	if err = cmp.Or(err, rpc.Error); err != nil {
		return nil, err
	}

	// app.clients.grant_types["identity"] allowed ?
	if !rpc.App.Clients().IsGrantTypeAllowed("identity") {
		rpc.Error = errors.Unauthorized(errors.Message(
			"auth: grant type not supported",
		))
		return rpc, rpc.Error
	}

	// Verifies given Contact profile
	// meets relative App constraints
	err = rpc.App.Clients().NewContact(contact)
	if err != nil {
		return rpc, err
	}

	// contact.Dc = rpc.App.GetDc()
	// Validate Contact.Iss VIA client App used to login ...
	// err = rpc.App.NewContact(contact)

	// previous session (port) resolved ?
	var trace []any
	hint := rpc.Session
	// sanitize rpc.Log context
	rpc.Session = nil
	rpc.Contact = nil

	// FindSession(!)
	if hint == nil {
		// FIXME: lookup SINGLE session( app_id, device_id );
		hint, err = api.Service.GetSession(
			rpc.Context, func(req *service.SessionListOptions) error {
				req.Dc = rpc.App.GetDc()
				req.AppId = rpc.App.ClientId()
				req.DeviceId = rpc.Device.Id
				// req.ContactId = nil
				// req.Token =     ""
				return nil
			},
		)

		if err != nil {
			rpc.Warn(
				"Failed lookup session",
				// dc + app + device
				"error", err,
			)
			hint, err = nil, nil
		}

		if hint != nil {
			trace = append(trace, "hint.session.id", hint.Id)
		}
	}

	// Captcha runs after NewContact, so an untrusted issuer fails without a Google call,
	// and before AddContact, so nothing is written until it passes.
	captcha, verified, err := verifyCaptcha(rpc.Context, rpc.Service.Options().Recaptcha, captchaInput{
		Settings: rpc.App.Captcha(),
		Session:  hint,
		Iss:      contact.Iss,
		Sub:      contact.Sub,
		Token:    model.GetHeaderH2(rpc.Header, model.H2_X_Captcha),
		RemoteIP: netIPstring(rpc.Device.IP()),
		Now:      rpc.Date,
	})
	if err != nil {
		logArgs := append(trace, "error", err)
		if verified != nil {
			logArgs = append(logArgs,
				"captcha.score", verified.Score,
				"captcha.action", verified.Action,
				"captcha.hostname", verified.Hostname,
				"captcha.error-codes", verified.ErrorCodes,
			)
		}
		rpc.Warn("[ Authorization ] Captcha REJECTED", logArgs...)
		return rpc, err
	}
	if captcha != nil {
		rpc.Info("[ Authorization ] Captcha VERIFIED", append(trace,
			"captcha.score", captcha.Score,
			"captcha.action", captcha.Action,
			"captcha.hostname", captcha.Hostname,
		)...)
	}

	// Save ( Update | Create ) given Contact profile as latest known source
	err = api.Service.AddContact(rpc.Context, contact)
	if err != nil {
		// Failed to save Contact latest source
		return rpc, err
	}

	// // Authorize Contact for Login
	// rpc.Contact = profile

	// if hint != nil {
	// 	// CHECK: has [access_token] grant been already assigned & active ?
	// 	if err := hint.Grant.Verify(rpc.Date); err == nil {
	// 		// Authorize WITH an active [access_token] granted !
	// 		rpc.Session = hint
	// 		rpc.Log(
	// 			rpc.Context, (slog.LevelInfo + 1),
	// 			"FOUND Authorization Token",
	// 			"session", slogx.DeferValue(func() slog.Value {
	// 				return slog.GroupValue(
	// 					slog.Int64("dc", hint.Dc),
	// 					slog.String("id", hint.Id),
	// 					slog.String("name", hint.Name),
	// 					slog.String("app.id", hint.AppId),
	// 					slog.Group("device",
	// 						"id", hint.Device.Id,
	// 						"push", (hint.Device.Push.GetToken() != nil),
	// 					),
	// 					slog.Group("contact",
	// 						"iss", hint.Contact.Iss,
	// 						"sub", hint.Contact.Sub,
	// 					),
	// 				)
	// 			}),
	// 		)
	// 		return rpc, nil
	// 	}
	// }

	// Prepare Session Authorization
	signIn := &model.ContactId{
		Dc:  contact.Dc,
		Id:  contact.Id,
		Iss: contact.Iss,
		Sub: contact.Sub,
	}
	// located ?
	session := hint
	// const (
	// 	active uint8 = iota
	// 	update
	// 	create
	// )
	// todo := uint8(active)

	// NewSession(!)
	if session == nil {
		session = &model.Authorization{
			Dc:   rpc.App.GetDc(),
			Id:   uuid.NewString(),
			IP:   rpc.Device.IP(),
			Date: rpc.Date,
			Name: model.SessionName(rpc.Device),
			// Grant:  &grant,
			AppId:    rpc.App.ClientId(),
			Device:   (*rpc.Device),
			Contact:  signIn,
			Metadata: make(map[string]any),
			// Current:  true,
		}

		rpc.Log(
			rpc.Context, (slog.LevelInfo + 1),
			"[ Authorization ] NEW Session", // NEW Device
			"session", slogx.DeferValue(func() slog.Value {
				var pushVia string // PUSH: service [VIA] kind ; not registered
				if regpush := session.Device.Push; regpush.GetToken() != nil {
					protom := session.Device.Push.ProtoReflect()
					pushVia = string(protom.WhichOneof(
						protom.Descriptor().Oneofs().ByName("token"),
					).Name())
				}
				return slog.GroupValue(
					slog.Int64("dc", session.Dc),
					slog.String("id", session.Id),
					slog.String("name", session.Name),
					slog.String("app.id", session.AppId),
					slog.Group("device",
						"id", session.Device.Id,
						"push", pushVia,
					),
					slog.Group("contact",
						"iss", session.Contact.Iss,
						"sub", session.Contact.Sub,
					),
				)
			}),
		)
	}

	signOut := session.Contact
	if !signIn.Equal(signOut) {
		if signOut != nil {
			rpc.Info(
				"[ Authorization ] Sign-OUT", append(trace,
					"contact", slogx.DeferValue(func() slog.Value {
						return slog.GroupValue(
							slog.String("id", signOut.Id),
							slog.String("iss", signOut.Iss),
							slog.String("sub", signOut.Sub),
						)
					}),
				)...,
			// "session", slogx.DeferValue(func() slog.Value {
			// 	return slog.GroupValue(
			// 		slog.Int64("dc", session.Dc),
			// 		slog.String("id", session.Id),
			// 		slog.String("name", session.Name),
			// 		slog.String("app.id", session.AppId),
			// 		slog.Group("device",
			// 			"id", session.Device.Id,
			// 			"push", (session.Device.Push.GetToken() != nil),
			// 		),
			// 		slog.Group("contact",
			// 			"iss", session.Contact.Iss,
			// 			"sub", session.Contact.Sub,
			// 		),
			// 	)
			// }),
			)
		}

		// SIGN-IN [NEW] Contact (identity)
		session.Contact = signIn

		rpc.Info(
			"[ Authorization ] Sign-IN", append(trace,
				"contact", slogx.DeferValue(func() slog.Value {
					return slog.GroupValue(
						slog.String("id", signIn.Id),
						slog.String("iss", signIn.Iss),
						slog.String("sub", signIn.Sub),
					)
				}),
			)...,
		// "session", slogx.DeferValue(func() slog.Value {
		// 	return slog.GroupValue(
		// 		slog.Int64("dc", session.Dc),
		// 		slog.String("id", session.Id),
		// 		slog.String("name", session.Name),
		// 		slog.String("app.id", session.AppId),
		// 		slog.Group("device",
		// 			"id", session.Device.Id,
		// 			"push", (session.Device.Push.GetToken() != nil),
		// 		),
		// 		slog.Group("contact",
		// 			"iss", session.Contact.Iss,
		// 			"sub", session.Contact.Sub,
		// 		),
		// 	)
		// }),
		)
	}

	// if session.Grant == nil {

	// todo = max(todo, update)
	// Generate NEW [access_token] for session Authorization !
	grant, err := service.TokenGen.Generate(
		model.TokenNoRefresh(),
		model.TokenNotBefore(rpc.Date),
		model.TokenScope(req.GetScope()),
	)

	if err != nil {
		return nil, err
	}

	// if grant.Token != "" && !strings.HasPrefix(grant.Token, handler.SessionTokenPrefix) {
	// 	grant.Token = handler.SessionTokenPrefix + grant.Token
	// }

	// assign !
	// revoked := session.Grant // current
	session.Grant = &grant // generated

	rpc.Info(
		// "NEW Token [RE]Generation",
		"[ Authorization ] NEW Token",
		"session", slogx.DeferValue(func() slog.Value {
			var pushVia string // PUSH: service [VIA] kind ; not registered
			if regpush := session.Device.Push; regpush.GetToken() != nil {
				protom := session.Device.Push.ProtoReflect()
				pushVia = string(protom.WhichOneof(
					protom.Descriptor().Oneofs().ByName("token"),
				).Name())
			}
			return slog.GroupValue(
				slog.Int64("dc", session.Dc),
				slog.String("id", session.Id),
				slog.String("name", session.Name),
				slog.String("app.id", session.AppId),
				slog.Group("device",
					"id", session.Device.Id,
					// "push", (session.Device.Push.GetToken() != nil),
					"push", pushVia,
				),
				slog.Group("contact",
					"id", session.Contact.Id,
					"iss", session.Contact.Iss,
					"sub", session.Contact.Sub,
				),
			)
		}),
	)
	// }

	// Written only here, after all checks passed, so a rejected login never mutates
	// the cached hint session.
	if captcha != nil {
		if session.Metadata == nil {
			session.Metadata = make(map[string]any)
		}
		session.Metadata[captchaMetadataKey] = captcha.metadata()
	}

	if hint == nil {
		// CREATE
		// TODO: save session last known state !
		err = rpc.Service.Options().Sessions.Create(
			rpc.Context, session,
		)
	} else {
		// UPDATE ; rotate session_token grant ; update last device info
		err = rpc.Service.Options().Sessions.Update(
			rpc.Context, session,
		)
	}

	if err != nil {
		return rpc, err
	}

	// Authorize contact & session + grant
	rpc.Contact = contact
	rpc.Session = session

	return rpc, nil
}

// // Authorization. credentials
// type Authorization struct {
// 	context.Context
// 	Date time.Time
// 	// // Credentials
// 	// DeviceId string
// 	// ClientId string
// 	// Authorization
// 	App     *model.Application // Client (VIA) App
// 	Client  model.Device       // Client (Device) app endpoint
// 	Session *model.Session     // IM service (internal) session
// 	// Authenticated credentials, e.g.: Token, JWT
// 	Creds any
// }

// isValidPushToken reports whether PUSH subscription has non-empty token.
func isValidPushToken(sub *v1.PUSHSubscription) bool {
	switch regtoken := sub.GetToken().(type) {
	case *v1.PUSHSubscription_Fcm:
		return (regtoken.Fcm != "")
	case *v1.PUSHSubscription_Apn:
		return (regtoken.Apn != "")
	case *v1.PUSHSubscription_Web:
		return (regtoken.Web.GetEndpoint() != "")
	case *v1.PUSHSubscription_WebProxyToken:
		return (regtoken.WebProxyToken != "")
	}
	return false
}

// checkPushServiceClient ensures the Application has PUSH service client
// configured to deliver to the [sub] token kind. nil [sub] - no check.
func checkPushServiceClient(pushClient *adminpb.PUSHServiceClient, sub *v1.PUSHSubscription) error {
	switch sub.GetToken().(type) {
	case *v1.PUSHSubscription_Fcm:
		if pushClient.GetFcm() == nil {
			// no client configuration == no support
			return errors.BadRequest(
				errors.Status("NO_FCMS_SERVICE"),
				errors.Message("register: no [app.service.push.FCMs] client configuration"),
			)
		}
	case *v1.PUSHSubscription_Apn:
		if pushClient.GetApn() == nil {
			// no client configuration == no support
			return errors.BadRequest(
				errors.Status("NO_APNS_SERVICE"),
				errors.Message("register: no [app.service.push.APNs] client configuration"),
			)
		}
	case *v1.PUSHSubscription_Web:
		if pushClient.GetWebPush().GetPublicKey() == "" {
			return errors.BadRequest(
				errors.Status("NO_WEB_PUSH_SERVICE"),
				errors.Message("register: no [app.service.push.web_push] keys"),
			)
		}

		return validSubscription(sub.GetWeb())
	case *v1.PUSHSubscription_WebProxyToken:
		if pushClient.GetWeb().GetProxy() == "" {
			return errors.BadRequest(
				errors.Status("NO_WEB_PROXY_SERVICE"),
				errors.Message("register: no [app.service.push.web.proxy] client configuration"),
			)
		}
	}
	return nil
}

func validSubscription(web *v1.WebPushSubscription) error {
	endpoint, err := neturl.Parse(web.GetEndpoint())
	point, secret := web.GetKey().GetP256Dh(), web.GetKey().GetAuth()

	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" ||
		len(point) != 65 || point[0] != 0x04 || len(secret) != 16 {
		return errors.BadRequest(
			errors.Status("WEB_SUBSCRIPTION_INVALID"),
			errors.Message("register: PUSH.(web) needs https endpoint, 65-byte p256dh and 16-byte auth"),
		)
	}

	return nil
}

// webPushKey returns the VAPID public key of the app.
func webPushKey(app *model.Application) (*v1.GetWebPushKeyResponse, error) {
	var key string
	if app != nil {
		key = app.Proto().GetService().GetPushService().GetWebPush().GetPublicKey()
	}

	if key == "" {
		return nil, errors.NotFound(
			errors.Status("NO_WEB_PUSH_KEY"),
			errors.Message("app: no web push keys"),
		)
	}

	return &v1.GetWebPushKeyResponse{PublicKey: key}, nil
}

// GetWebPushKey returns the VAPID public key of the caller's app.
func (api *AccountService) GetWebPushKey(ctx context.Context, _ *v1.GetWebPushKeyRequest) (*v1.GetWebPushKeyResponse, error) {
	rpc, err := api.Service.GetContext(
		ctx, service.Authenticate{
			Require: true,
			Schemes: []service.AuthenticationScheme{
				auth.TokenAuthentication{},
				auth.JWTokenAuthentication{},
			},
		},
	)

	if err = cmp.Or(err, rpc.Error); err != nil {
		return nil, err
	}

	return webPushKey(rpc.App)
}
