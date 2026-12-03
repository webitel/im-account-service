package auth

import (
	"cmp"
	"strconv"

	webitel "github.com/webitel/im-account-service/internal/client/webitel/auth"
	adpb "github.com/webitel/im-account-service/internal/client/webitel/proto/gen/auth"
	"github.com/webitel/im-account-service/internal/model"
	"github.com/webitel/im-account-service/internal/service"
)

// Webitel Authentication scheme
type WebitelAuthentication struct {
	Client *webitel.Client
}

// var _ service.Authentication = WebitelAuthentication{}

// Authenticate ctx.Account (User) Identity.
// [ACR] stands for [A]uthenticated [C]redentials [R]ule.
// If [acr] was returned, it means that the authorization data
// satisfies the authentication scheme policy and no further methods will be involved
//
// Non-nil [acr] indicates accept of credentials
// Non-nil [err] indicates failure of verification
func (x WebitelAuthentication) Authenticate(rpc *service.Context, hint bool) (acr any, err error) {
	// [X-Webitel-Access]: [token] ; Authorization
	bearer := model.GetHeaderH2(
		rpc.Header, model.H2_X_Access_Token,
	)
	if bearer == "" {
		// No Authorization !
		return nil, nil
	}

	debug, err := x.Client.Inspect(
		rpc.Context, bearer,
		webitel.InspectDate(rpc.Date),
	)

	if debug == nil {
		// Not Sure ..
		return nil, err
	}

	if err != nil {
		// Invalid !
		return err, err
	}

	// [X-Webitel-Client]: [app-id] ; OPTIONAL
	// err = AppAuthorization(false)(rpc)
	err = ClientAuthentication{
		// Hint:      nil, // []string{},
		Require: false,
		// GrantType: "",
	}.Do(rpc)

	if err != nil {
		// Header specified, but invalid
		return bearer, err
	}

	app := rpc.App
	if app != nil && app.GetDc() != debug.Dc {
		// Cross-DC App (Client) usage attempt !
		return bearer, ErrClientUnauthorized
	}

	const contactIssuer = model.WebitelIssuer
	const contactProto = "webitel"

	endUser := &model.Contact{
		Dc:       debug.Dc,
		Id:       "", // unknown
		Iss:      contactIssuer,
		Sub:      strconv.FormatInt(debug.UserId, 10),
		App:      "", // none ; default: domain.(app)
		Type:     contactProto,
		Name:     cmp.Or(debug.Name, debug.Username),
		ChatName: debug.GetChatName(),
		Username: debug.Username,
		// GivenName:           "",
		// MiddleName:          "",
		// FamilyName:          "",
		// Birthdate:           "",
		// Zoneinfo:            "",
		// Profile:             "",
		// Picture:             "",
		// Gender:              "",
		// Locale:              "",
		// Email:               "",
		// EmailVerified:       false,
		// PhoneNumber:         "",
		// PhoneNumberVerified: false,
		// Metadata:            map[string]any{},
		// CreatedAt:           time.Time{},
		// UpdatedAt:           &time.Time{},
		// DeletedAt:           &time.Time{},
	}

	if app == nil {
		endUser.App = "domain" // default
	} else {
		endUser.App = app.ClientId()
	}

	if debug.UpdatedAt > 0 {
		// epoch:milli
		date := model.Timestamp.Date(debug.UpdatedAt)
		endUser.UpdatedAt = &date
	}

	// Save / Update latest Contact profile info
	err = rpc.Service.AddContact(rpc.Context, endUser)
	if err != nil {
		// failed to persist latest contact info
		return bearer, err
	}

	// Authorize Webitel end-User
	rpc.Contact = endUser
	rpc.Permissions = webitelPermissions(debug.GetPermissions())

	// Find session for ( device + contact )
	// err = DeviceAuthorization(false)(rpc)
	err = DeviceAuthentication{
		Require: false,
	}.Do(rpc)

	if err != nil {
		return bearer, err
	}

	rpc.Session = nil
	session := rpc.Session

	if rpc.Device.Id != "" {
		session, err = rpc.Service.GetSession(
			rpc.Context, func(req *service.SessionListOptions) error {
				// UNIQUE( device_id, contact_id )
				req.DeviceId = rpc.Device.Id
				req.ContactId = &model.ContactId{
					Dc:  endUser.Dc,
					Id:  endUser.Id,
					Iss: endUser.Iss,
					Sub: endUser.Sub,
				}
				req.Dc = endUser.Dc
				return nil
			},
		)
		if err != nil {
			// Failed lookup session
			return bearer, err
		}
	}

	if session == nil {
		// Not Found ; Init ..
		session = &model.Authorization{
			Id:     "", // Not Found
			Dc:     endUser.Dc,
			IP:     rpc.Device.IP(),
			Date:   rpc.Date,
			Name:   model.SessionName(rpc.Device),
			AppId:  "",            // UUID NULL ; app.(domain)
			Device: (*rpc.Device), // shallowcopy
			Contact: &model.ContactId{
				Dc:  endUser.Dc,
				Id:  endUser.Id,
				Iss: endUser.Iss,
				Sub: endUser.Sub,
			},
			Metadata: make(map[string]any),
			Current:  false,
			//Grant:    nil,
		}

		if app != nil {
			session.AppId = app.ClientId() // UUID
		}
	} else {
		// [FROM]: latest Device info
		session.Device = model.Device{
			Id:   cmp.Or(rpc.Device.Id, session.Device.Id),
			App:  rpc.Device.App,      // latest
			Addr: rpc.Device.Addr,     // latest
			From: session.Device.From, // storage
			Push: session.Device.Push, // storage
			Voip: session.Device.Voip, // storage
		}
	}

	// Webitel (session) Authorization prepared
	// No (internal) token [grant] assignment
	rpc.Dc = session.Dc
	rpc.Session = session

	return bearer, nil
}

func webitelPermissions(grants []*adpb.Permission) []string {
	if len(grants) == 0 {
		return nil
	}

	ids := make([]string, 0, len(grants))
	for _, grant := range grants {
		if id := grant.GetId(); id != "" {
			ids = append(ids, id)
		}
	}

	return ids
}

// String policy name
func (WebitelAuthentication) String() string {
	return "webitel"
}
