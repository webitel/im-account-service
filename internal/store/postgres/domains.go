package postgres

import (
	"context"
	goerrors "errors"

	"github.com/jackc/pgx/v5"

	"github.com/webitel/im-account-service/infra/postgres"
	"github.com/webitel/im-account-service/internal/store"
)

type DomainStore struct {
	dbo *postgres.DB
}

func NewDomainStore(dbo *postgres.DB) *DomainStore {
	return &DomainStore{dbo: dbo}
}

var _ store.DomainStore = (*DomainStore)(nil)

// GetDomainName returns lower-cased [directory.wbt_domain.name] ; empty if not found.
func (c *DomainStore) GetDomainName(ctx context.Context, dc int64) (string, error) {
	var name string
	err := c.dbo.Client().QueryRow(
		ctx, `SELECT lower(name) FROM directory.wbt_domain WHERE dc = $1`, dc,
	).Scan(&name)
	if goerrors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return name, err
}
