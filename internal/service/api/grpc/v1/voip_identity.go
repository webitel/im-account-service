package v1

import (
	"context"
	"log/slog"
	"strings"

	grpcsrv "github.com/webitel/im-account-service/infra/server/grpc"
	"github.com/webitel/im-account-service/internal/errors"
	"github.com/webitel/im-account-service/internal/store"
	voippb "github.com/webitel/im-account-service/proto/gen/im/service/voip/v1"
)

// Default and maximum [voippb.ContactRequest.Size].
const (
	voipContactsDefaultSize = 16
	voipContactsMaxSize     = 128
)

// VoipIdentityService implements the internal [voippb.IdentityServer]:
// resolves the IM Contact SIP AOR (user@realm) to route the call to.
type VoipIdentityService struct {
	voippb.UnimplementedIdentityServer

	store  store.VoipContactStore
	logger *slog.Logger
}

var _ voippb.IdentityServer = (*VoipIdentityService)(nil)

func NewVoipIdentityService(storage store.VoipContactStore, logger *slog.Logger) *VoipIdentityService {
	return &VoipIdentityService{store: storage, logger: logger}
}

func RegisterVoipIdentityService(server *grpcsrv.Server, handler *VoipIdentityService) {
	voippb.RegisterIdentityServer(server.Server, handler)
}

// GetContact lookup for the VoIP / SIP Contact identity.
func (c *VoipIdentityService) GetContact(ctx context.Context, req *voippb.ContactRequest) (*voippb.ContactList, error) {

	search := store.SearchVoipContactRequest{
		Context: ctx,
		Dc:      req.GetDc(),
		Realm:   strings.TrimSpace(req.GetRealm()),
		App:     strings.TrimSpace(req.GetApp()),
		Q:       strings.TrimSpace(req.GetQ()),
		Page:    int(req.GetPage()),
		Size:    int(req.GetSize()),
	}

	if search.Dc <= 0 && search.Realm == "" {
		return nil, errors.BadRequest(
			errors.Status("BAD_REQUEST"),
			errors.Message("voip: contact.( dc | realm ) required"),
		)
	}

	// Caller party to resolve the call policy against ;
	// unset - lookup only (e.g. the caller name) ; each Contact is declined (403)
	var err error
	if search.From, err = inputPeer("from.(peer)", req.GetFrom()); err != nil {
		return nil, err
	}

	switch {
	case search.Size <= 0:
		search.Size = voipContactsDefaultSize
	case search.Size > voipContactsMaxSize:
		search.Size = voipContactsMaxSize
	}

	res := &voippb.ContactList{
		Page: max(1, req.GetPage()),
	}

	// [To] contact identifiers ; the format is validated by the store ; invalid - never found
	search.Id = req.GetId()

	list, err := c.store.SearchVoipContacts(search)
	if err != nil {
		c.logger.ErrorContext(ctx, "voip: search contacts", "error", err)
		return nil, err
	}

	res.Data = list.Data
	res.Next = (list.Next != nil)

	return res, nil
}

// inputPeer converts the [voippb.InputPeer] of the request [field] ; nil - NOT given.
// Only the presence is checked here ; the identifiers format is validated by the store,
// the options supported - by the field (method) using it.
// Invalid - (400) Bad Request: "voip: {field}.{option} invalid".
func inputPeer(field string, input *voippb.InputPeer) (store.InputPeer, error) {
	invalid := func(option string) error {
		return errors.BadRequest(
			errors.Status("BAD_REQUEST"),
			errors.Message("voip: %s.%s invalid", field, option),
		)
	}
	switch peer := input.GetKind().(type) {
	case nil:
		// NOT given
		return nil, nil
	case *voippb.InputPeer_SessionId:
		id := strings.TrimSpace(peer.SessionId)
		if id == "" {
			return nil, invalid("session_id")
		}
		return store.InputPeerSessionId(id), nil
	case *voippb.InputPeer_Id:
		id := strings.TrimSpace(peer.Id)
		if id == "" {
			return nil, invalid("id")
		}
		return store.InputPeerContactId(id), nil
	case *voippb.InputPeer_User:
		// IM end-User VIA the App ; NOT the device (session)
		id := strings.TrimSpace(peer.User.GetId())
		if id == "" {
			return nil, invalid("user.id")
		}
		return store.InputPeerUser{
			Id:  id,
			App: strings.TrimSpace(peer.User.GetApp()),
		}, nil
	}
	return nil, errors.BadRequest(
		errors.Status("BAD_REQUEST"),
		errors.Message("voip: %s.(type) not supported", field),
	)
}
