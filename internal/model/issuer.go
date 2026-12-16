package model

import (
	"slices"
	"strings"

	"github.com/webitel/im-account-service/internal/errors"
)

// GateContactTypes are the text gateway (provider) Contact issuers / types,
// as issued by the im-providers-service ; see: internal/core/model/gate.go [ParseGateType].
// These may be messaged, but do NOT support VoIP calls (yet).
var GateContactTypes = []string{
	"facebook",
	"instagram",
	"whatsapp",
	"telegram_bot",
	"telegram_app",
	"viber",
	"viber_bm",
	"custom",
}

// IsGateContactType reports whether [ctype] is the text gateway (provider) Contact type.
func IsGateContactType(ctype string) bool {
	return slices.Contains(GateContactTypes, ctype)
}

// reserved (system) issuers ; Contact types
var knownIssuers = append([]string{
	"user", "contact",
	"bot", "script", "scheme",
	"app", "service", "server",
	// services
	"webitel",
	"engine",
	"workflow", "flow",
	// gateways
	"signal",
	"telegram",
}, GateContactTypes...)

// isReservedIssuer reports whether [issuer] (or Contact type) is reserved ; case-insensitive.
//
// [NOTE]: issuers are compared case-sensitive (RFC 7519 §2: StringOrURI, no canonicalization),
// so is the Contact lookup (match). This is a deny list, not a match: folding the case only rejects more,
// e.g. "Webitel" or "BOT", that look like the system ones ; it never grants anything.
func isReservedIssuer(issuer string) bool {
	return slices.ContainsFunc(knownIssuers, func(known string) bool {
		return strings.EqualFold(known, issuer)
	})
}

// ValidateAppIDp validates the [app.clients.iDp] trusted issuers and their Contact types:
// none of them may be reserved (system) value, e.g. the text gateways [GateContactTypes],
// so the App Contacts never conflict with the system (well-known) ones.
func ValidateAppIDp(idp map[string]string) error {
	for issuer, ctype := range idp {
		if err := isValidIssuer(issuer); err != nil {
			return err
		}
		if ctype != "" && isReservedIssuer(ctype) {
			return errors.BadRequest(
				errors.Status("BAD_ISSUER"),
				errors.Message("identity: issuer( %s ); contact type( %s ); reserved", issuer, ctype),
			)
		}
	}
	return nil
}

func isValidIssuer(issuer string) error {
	if len(issuer) == 0 {
		return errors.BadRequest(
			errors.Status("BAD_ISSUER"),
			errors.Message("identity: issuer( !string ); required"),
		)
	}

	// ASCII only
	for i, c := range issuer {
		switch {
		// case IsDigit(c):
		// case IsLower(c):
		// case IsUpper(c):
		case ' ' < c && c <= '~':
			// ANY printable ASCII character ; no [white]space(s)
			continue
		}

		return errors.BadRequest(
			errors.Status("BAD_ISSUER"),
			errors.Message("identity: issuer( %s ); invalid character at position %d", issuer, (i+1)),
		)
	}

	if isReservedIssuer(issuer) {
		return errors.BadRequest(
			errors.Status("BAD_ISSUER"),
			errors.Message("identity: issuer( %s ); reserved", issuer),
		)
	}

	// [ OK ]
	return nil
}
