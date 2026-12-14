package store

import (
	"context"

	"github.com/google/uuid"

	"github.com/webitel/im-account-service/internal/model"
)

// VoipContactStore resolves the IM Contacts VoIP / SIP identity.
type VoipContactStore interface {
	// SearchVoipContacts returns the VoIP / SIP identity of the IM Contacts found,
	// resolved: Contact kind, SIP user to route the call to, SIP decline status ..
	SearchVoipContacts(SearchVoipContactRequest) (*model.Dataset[model.VoipContact], error)
}

type SearchVoipContactRequest struct {
	context.Context
	Dc    int64       // contact.domain_id ; either [Dc] or [Realm] REQUIRED
	Realm string      // lower(domain.name)
	App   string      // contact.application_id
	Id    []uuid.UUID // contact.id
	Q     string      // contact.name -or- username ; case-insensitive substring

	Page int // offset
	Size int // limit, per page
}
