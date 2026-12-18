package model

import (
	"encoding/base64"
	"strings"

	"github.com/google/uuid"

	voippb "github.com/webitel/im-account-service/proto/gen/im/service/voip/v1"
)

// VoipContact is the VoIP / SIP Contact identity ; the SIP model of the IM Contact,
// to route the call to. NOT the IM Contact (contacts.Contact) model itself.
type VoipContact = voippb.Contact

// SIP response status codes of the [VoipContact.Status] ; NOT the gRPC codes.
const (
	SipStatusForbidden              = 403
	SipStatusNotFound               = 404
	SipStatusTemporarilyUnavailable = 480
	SipStatusBusyHere               = 486
	SipStatusDecline                = 603
)

// ParseVoipUserId parses the SIP AOR user, as issued by [VoipUserId],
// into the IM Contact id. Accepts the base64url(uuid) -or- the UUID itself.
func ParseVoipUserId(user string) (uuid.UUID, bool) {
	user = strings.TrimSpace(user)
	if len(user) == base64.RawURLEncoding.EncodedLen(16) { // 22
		if data, err := base64.RawURLEncoding.DecodeString(user); err == nil {
			id, err := uuid.FromBytes(data)
			return id, err == nil && id != uuid.Nil
		}
	}
	id, err := uuid.Parse(user)
	return id, err == nil && id != uuid.Nil
}
