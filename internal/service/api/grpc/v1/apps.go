package v1

import (
	"context"
	stderrors "errors"
	"log/slog"
	"slices"

	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/protobuf/proto"

	grpcsrv "github.com/webitel/im-account-service/infra/server/grpc"
	"github.com/webitel/im-account-service/internal/errors"
	"github.com/webitel/im-account-service/internal/model"
	"github.com/webitel/im-account-service/internal/store"
	impb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

type ApplicationService struct {
	impb.UnimplementedApplicationsServer

	store   store.AppStore
	logger  *slog.Logger
	subject func() string
	clients []string
}

// AppOption customizes ApplicationService.
type AppOption func(*ApplicationService)

// WithWebPush enables VAPID key generation and sets the source of the
// current `push.web.subject`, read on every response.
func WithWebPush(subject func() string) AppOption {
	return func(c *ApplicationService) {
		c.subject = subject
	}
}

// WithKeyClients sets the mTLS peer names allowed to call GetWebPushSecret.
func WithKeyClients(clients []string) AppOption {
	return func(c *ApplicationService) {
		c.clients = clients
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

		if key := s.GetPushService().GetWebPush(); key != nil {
			key.PrivateKey = ""
		}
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
		if stderrors.Is(err, store.ErrSecretCodec) {
			c.logger.ErrorContext(ctx, "create app: encode secrets", "error", err)

			return nil, errors.Internal(
				errors.Status("VAPID_KEY_FAILED"),
				errors.Message("create app: cannot store web push key"),
			)
		}

		return nil, err
	}

	return c.present(app.Proto()), nil
}

// withVAPID returns a copy of input with a fresh key pair; without WithWebPush
// no keys are generated.
func (c *ApplicationService) withVAPID(ctx context.Context, input *impb.InputApp) (*impb.InputApp, error) {
	if c.subject == nil {
		return input, nil
	}

	key, err := model.GenerateVAPID()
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

// GetWebPushSecret returns the VAPID key pair with the plaintext private key.
func (c *ApplicationService) GetWebPushSecret(ctx context.Context, req *impb.GetWebPushSecretRequest) (*impb.GetWebPushSecretResponse, error) {
	if !allowedPeer(ctx, c.clients) {
		return nil, errors.Forbidden(errors.Message("web push secret: peer is not allowed"))
	}

	if req.GetAppId() == "" {
		return nil, errors.BadRequest(errors.Message("web push secret: app_id required"))
	}

	list, err := c.store.Search(store.SearchAppRequest{Context: ctx, Id: req.GetAppId()})
	if err != nil {
		return nil, err
	}

	for _, row := range list.Data {
		app := row.Proto()
		if app.GetId() != req.GetAppId() {
			continue
		}

		key := app.GetService().GetPushService().GetWebPush()
		if key == nil {
			break
		}

		// The store drops a private key it cannot decrypt.
		if key.GetPrivateKey() == "" {
			return nil, errors.Internal(
				errors.Status("VAPID_KEY_FAILED"),
				errors.Message("web push secret: cannot read web push key"),
			)
		}

		if c.subject != nil {
			key.Subject = c.subject()
		}

		return &impb.GetWebPushSecretResponse{WebPush: key}, nil
	}

	return nil, errors.NotFound(
		errors.Status("NO_WEB_PUSH_KEY"),
		errors.Message("web push secret: app has no web push key"),
	)
}

// allowedPeer reports whether the verified TLS client certificate carries a
// CN or DNS SAN listed in names.
func allowedPeer(ctx context.Context, names []string) bool {
	info, ok := peer.FromContext(ctx)
	if !ok || info == nil {
		return false
	}

	tlsInfo, ok := info.AuthInfo.(credentials.TLSInfo)
	if !ok || len(tlsInfo.State.VerifiedChains) == 0 || len(tlsInfo.State.PeerCertificates) == 0 {
		return false
	}

	cert := tlsInfo.State.PeerCertificates[0]

	return slices.ContainsFunc(names, func(name string) bool {
		return name == cert.Subject.CommonName || slices.Contains(cert.DNSNames, name)
	})
}
