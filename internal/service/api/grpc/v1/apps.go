package v1

import (
	"context"
	"log/slog"

	"google.golang.org/protobuf/proto"

	grpcsrv "github.com/webitel/im-account-service/infra/server/grpc"
	"github.com/webitel/im-account-service/internal/crypto"
	"github.com/webitel/im-account-service/internal/errors"
	"github.com/webitel/im-account-service/internal/model"
	"github.com/webitel/im-account-service/internal/store"
	impb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

type ApplicationService struct {
	impb.UnimplementedApplicationsServer

	store     store.AppStore
	logger    *slog.Logger
	encrypter crypto.Encrypter
	subject   func() string
}

// AppOption customizes ApplicationService.
type AppOption func(*ApplicationService)

// WithWebPush sets the VAPID private key encrypter and the source of the
// current `push.web.subject`, read on every response.
func WithWebPush(encrypter crypto.Encrypter, subject func() string) AppOption {
	return func(c *ApplicationService) {
		c.encrypter = encrypter
		c.subject = subject
	}
}

var _ impb.ApplicationsServer = (*ApplicationService)(nil)

func NewApplicationService(storage store.AppStore, logger *slog.Logger, opts ...AppOption) *ApplicationService {
	service := &ApplicationService{store: storage, logger: logger}
	for _, apply := range opts {
		apply(service)
	}

	return service
}

func RegisterApplicationService(server *grpcsrv.Server, handler *ApplicationService) {
	impb.RegisterApplicationsServer(server.Server, handler)
}

// ------------------------------- [API] v1 ---------------------------------------- //

// func (c *ApplicationService) mustEmbedUnimplementedApplicationsServer() {}

// Get Application(s) list
func (c *ApplicationService) SearchApps(ctx context.Context, req *impb.SearchAppRequest) (*impb.ApplicationList, error) {
	// return c.UnimplementedApplicationsServer.SearchApps(ctx, req)

	list, err := c.store.Search(store.SearchAppRequest{
		Context: ctx,
		Dc:      req.GetDc(),
		Id:      req.GetId(),
		Page:    int(req.GetPage()),
		Size:    int(req.GetSize()),
	})

	if err != nil {
		return nil, err
	}

	res := &impb.ApplicationList{
		Data: make([]*impb.Application, 0, len(list.Data)),
		Page: max(1, req.GetPage()),
		Next: (list.Next != nil),
	}

	for _, row := range list.Data {
		res.Data = append(res.Data, c.present(row.Proto()))
	}

	return res, nil
}

// present masks secrets and fills the read-time VAPID subject.
func (c *ApplicationService) present(app *impb.Application) *impb.Application {
	if key := app.GetService().GetPushService().GetWebPush(); key != nil && c.subject != nil {
		key.Subject = c.subject()
	}

	return maskAppSecrets(app)
}

// Mutates app in place, so it must be a copy (row.Proto() clones).
// Push credentials and send_update.token are kept on purpose: im-delivery-service
// reads them from SearchApps to deliver notifications.
func maskAppSecrets(app *impb.Application) *impb.Application {
	if c := app.GetCaptcha(); c != nil {
		c.Secret = ""
	}

	if s := app.GetService(); s != nil {
		s.Secret = ""
	}

	return app
}

func (c *ApplicationService) DeleteApps(ctx context.Context, req *impb.DeleteAppRequest) (*impb.ApplicationList, error) {
	return c.UnimplementedApplicationsServer.DeleteApps(ctx, req)
}

func (c *ApplicationService) CreateApp(ctx context.Context, req *impb.CreateAppRequest) (*impb.Application, error) {
	// return c.UnimplementedApplicationsServer.CreateApp(ctx, req)

	input := req.GetApp()
	if err := model.ValidateInputApp(input); err != nil {
		return nil, err
	}

	input, err := c.withVAPID(ctx, input)
	if err != nil {
		return nil, err
	}

	app, err := c.store.Create(
		store.CreateAppRequest{
			Context: ctx,
			App:     model.NewApplication(input),
		},
	)

	if err != nil {
		return nil, err
	}

	return c.present(app.Proto()), nil
}

// withVAPID returns a copy of input with a fresh key pair; without an
// encrypter no keys are generated.
func (c *ApplicationService) withVAPID(ctx context.Context, input *impb.InputApp) (*impb.InputApp, error) {
	if c.encrypter == nil {
		return input, nil
	}

	key, err := model.GenerateVAPID(ctx, c.encrypter)
	if err != nil {
		c.logger.ErrorContext(ctx, "create app: generate VAPID key", "error", err)

		return nil, errors.Internal(
			errors.Status("VAPID_KEY_FAILED"),
			errors.Message("create app: cannot generate web push key"),
		)
	}

	input = proto.CloneOf(input)
	if input.GetService() == nil {
		input.Service = &impb.AppService{}
	}

	if input.GetService().GetPushService() == nil {
		input.Service.PushService = &impb.PUSHServiceClient{}
	}

	input.Service.PushService.WebPush = key

	return input, nil
}

// NOTE: when implemented, must call model.ValidateInputApp(req.GetApp()) before persisting.
func (c *ApplicationService) UpdateApp(ctx context.Context, req *impb.UpdateAppRequest) (*impb.Application, error) {
	return c.UnimplementedApplicationsServer.UpdateApp(ctx, req)
}
