package store

import (
	"context"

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
	Dc    int64    // contact.domain_id ; either [Dc] or [Realm] REQUIRED
	Realm string   // lower(domain.name)
	App   string   // [VIA] session.app_id (client_id) ; push_originate devices scope ; NOT contact.application_id
	Id    []string // contact.id ; UUID -or- base64url(UUID), the SIP AOR user ; invalid - never found
	Q     string   // contact.name -or- username ; case-insensitive substring

	// Caller party to resolve the call policy against, within the same domain ;
	// nil - lookup only (e.g. the caller name) ; each call is then declined (403):
	//   - [InputPeerSessionId] : IM end-User device ; MUST be alive (im_account.sip_subscriber) ;
	//   - [InputPeerContactId] : [bot], [webitel] ONLY ; IM end-User MUST be given by the session ;
	//   - [InputPeerUser]      : resolved as the contact ; [App] ignored (yet).
	// The identifiers format is validated by the store ; invalid - (400) Bad Request.
	From InputPeer

	Page int // offset
	Size int // limit, per page
}

// InputPeer is the party (peer) identity input ; one of:
//   - [InputPeerSessionId] : IM end-User device (session) ;
//   - [InputPeerContactId] : contact ; any kind ;
//   - [InputPeerUser]      : IM end-User VIA the App ; NOT the device (session).
//
// Identifiers are given as is ; the store parses (validates) them.
// The field using it documents the options it supports and how.
type InputPeer interface {
	isInputPeer()
}

// InputPeerSessionId is the IM end-User device (session) identifier.
type InputPeerSessionId string

// InputPeerContactId is the contact identifier.
type InputPeerContactId string

// InputPeerUser is the IM end-User identity VIA the App.
type InputPeerUser struct {
	Id  string // contact identifier
	App string // [VIA] app.(client).id
}

func (InputPeerSessionId) isInputPeer() {}
func (InputPeerContactId) isInputPeer() {}
func (InputPeerUser) isInputPeer()      {}
