package model

import (
	"net/url"

	"github.com/webitel/im-account-service/internal/errors"
	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

// ValidateAppPushService enforces that web.proxy, when set, is an absolute http(s) URL
// without query or fragment, because the device token is appended to its path.
func ValidateAppPushService(push *adminpb.PUSHServiceClient) error {
	proxy := push.GetWeb().GetProxy()
	if proxy == "" {
		return nil
	}

	parsed, err := url.Parse(proxy)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
		parsed.RawQuery != "" || parsed.Fragment != "" || parsed.ForceQuery {
		return errors.BadRequest(
			errors.Status("BAD_APP_PUSH_SERVICE"),
			errors.Message("app: service.push.web.proxy( %s ); absolute http(s) URL without query required", proxy),
		)
	}

	return nil
}
