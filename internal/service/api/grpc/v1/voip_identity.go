package v1

import (
	"context"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	grpcsrv "github.com/webitel/im-account-service/infra/server/grpc"
	"github.com/webitel/im-account-service/internal/errors"
	"github.com/webitel/im-account-service/internal/model"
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

	switch {
	case search.Size <= 0:
		search.Size = voipContactsDefaultSize
	case search.Size > voipContactsMaxSize:
		search.Size = voipContactsMaxSize
	}

	res := &voippb.ContactList{
		Page: max(1, req.GetPage()),
	}

	if ids := req.GetId(); len(ids) > 0 {
		seen := make(map[uuid.UUID]bool, len(ids))
		for _, user := range ids {
			id, ok := model.ParseVoipUserId(user)
			if !ok || seen[id] {
				continue // invalid AOR user ; never found
			}
			seen[id] = true
			search.Id = append(search.Id, id)
		}
		if len(search.Id) == 0 {
			return res, nil // nothing to be found
		}
	}

	list, err := c.store.SearchVoipContacts(search)
	if err != nil {
		c.logger.ErrorContext(ctx, "voip: search contacts", "error", err)
		return nil, err
	}

	res.Data = list.Data
	res.Next = (list.Next != nil)

	return res, nil
}
