package v1

import (
	"log/slog"

	"go.uber.org/fx"

	"github.com/webitel/im-account-service/config"
	"github.com/webitel/im-account-service/internal/store"
)

type appsParams struct {
	fx.In

	Store  store.AppStore
	Logger *slog.Logger
	Config *config.Config
}

func provideApps(params appsParams) *ApplicationService {
	return NewApplicationService(params.Store, params.Logger, WithWebPush(config.PushSubject), WithKeyClients(params.Config.Push.Web.KeyClients))
}

var Module = fx.Module(
	"grpc",
	// options
	fx.Provide(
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
