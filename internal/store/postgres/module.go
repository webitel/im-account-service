package postgres

import (
	"go.uber.org/fx"

	"github.com/webitel/im-account-service/internal/crypto"
	"github.com/webitel/im-account-service/internal/store"
)

var Module = fx.Module(
	"store", fx.Provide(
		crypto.DefaultCodec,
		fx.Annotate(NewAppStore, fx.As(new(store.AppStore))),
		fx.Annotate(NewSessionStore, fx.As(new(store.SessionStore))),
		fx.Annotate(NewDomainStore, fx.As(new(store.DomainStore))),
		fx.Annotate(NewVoipContactStore, fx.As(new(store.VoipContactStore))),
	),
)
