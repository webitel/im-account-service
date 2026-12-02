package store

import "context"

// DomainStore resolves Webitel business (domain) account details.
type DomainStore interface {
	// GetDomainName returns the business (domain) name ; e.g.: SIP realm.
	// Empty, if not found.
	GetDomainName(ctx context.Context, dc int64) (string, error)
}
