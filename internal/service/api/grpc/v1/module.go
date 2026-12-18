package v1

import (
	"log/slog"

	"go.uber.org/fx"

	"github.com/webitel/im-account-service/config"
	"github.com/webitel/im-account-service/internal/crypto"
	"github.com/webitel/im-account-service/internal/store"
)

type appsParams struct {
	fx.In

	Store     store.AppStore
	Logger    *slog.Logger
	Encrypter crypto.Encrypter
}

func provideApps(params appsParams) *ApplicationService {
	return NewApplicationService(params.Store, params.Logger, WithWebPush(params.Encrypter, config.PushSubject))
}

var Module = fx.Module(
	"grpc",
	// options
	fx.Provide(
		crypto.Default,
		NewAccountService,
		provideApps,
		NewVoipIdentityService,
	),
	fx.Invoke(
		RegisterAccountService,
		RegisterApplicationService,
		RegisterVoipIdentityService,
	),
)
