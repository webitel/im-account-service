package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/pflag"

	"github.com/webitel/webitel-go-kit/appconfig"
)

type Config struct {
	Service   ServiceConfig      `mapstructure:"service"`
	Log       appconfig.Log      `mapstructure:"log"`
	Postgres  appconfig.Postgres `mapstructure:"postgres"`
	Redis     appconfig.Redis    `mapstructure:"redis"`
	Consul    appconfig.Consul   `mapstructure:"consul"`
	Pubsub    appconfig.Pubsub   `mapstructure:"pubsub"`
	Profiler  appconfig.Profiler `mapstructure:"profiler"`
	Recaptcha RecaptchaConfig    `mapstructure:"recaptcha"`
	Voip      VoipConfig         `mapstructure:"voip"`
	Push      PushConfig         `mapstructure:"push"`
}

type PushConfig struct {
	Web PushWebConfig `mapstructure:"web"`
}

var subject atomic.Pointer[string]

// PushSubject returns the current VAPID subject; unlike the Config fields it is
// safe to read while hot reload replaces the config.
func PushSubject() string {
	if value := subject.Load(); value != nil {
		return *value
	}

	return ""
}

type PushWebConfig struct {
	Subject string `mapstructure:"subject"` // VAPID subject: mailto: or https: URI

	KeyClients []string `mapstructure:"key_clients"` // mTLS peer names allowed to read the VAPID private key
}

// VoipConfig is the base VoIP / SIP calls configuration, issued to the
// external Contacts as VoipAccount, unless Application.service.voip is set
// (then it is used as a whole, NOT merged). Calls are disabled when neither
// proxy nor ws_uri is set.
type VoipConfig struct {
	Proxy      []string      `mapstructure:"proxy"`       // SIP outbound proxy URI(s), e.g.: sip:sip.example.org:5061;transport=tls;lr
	Registrar  string        `mapstructure:"registrar"`   // SIP registrar URI, if differs from the proxy
	Expires    int32         `mapstructure:"expires"`     // Registration expiration (seconds) requested by the client
	WsURI      string        `mapstructure:"ws_uri"`      // SIP over WebSocket URI, for WebRTC clients
	Video      bool          `mapstructure:"video"`       // Video calls enabled
	STUN       []string      `mapstructure:"stun"`        // STUN server URL(s)
	TURN       []string      `mapstructure:"turn"`        // TURN server URL(s)
	TURNSecret string        `mapstructure:"turn_secret"` // TURN REST API shared secret ; temporary credentials
	TURNTTL    time.Duration `mapstructure:"turn_ttl"`    // TURN temporary credentials lifetime
	SecretTTL  time.Duration `mapstructure:"secret_ttl"`  // SIP secret (password) lifetime ; rotated once half of it has elapsed
	SRTP       string        `mapstructure:"srtp"`        // SRTP policy: disabled | optional | mandatory
	SRTPKeying []string      `mapstructure:"srtp_keying"` // SRTP keying: sdes | dtls ; in the order of preference
	Codecs     []string      `mapstructure:"codecs"`      // Codec names, in the order of preference
}

// The secret is per application (Application.captcha), not global.
type RecaptchaConfig struct {
	URL     string        `mapstructure:"url"`
	Timeout time.Duration `mapstructure:"timeout"`
}

type ServiceConfig struct {
	Addr       string             `mapstructure:"addr"`
	Connection appconfig.GRPCConn `mapstructure:"conn"`
}

// LoadServerConfig loads the full configuration required by the gRPC server.
// Sections: Log, Postgres, Redis, Consul, Pubsub, Profiler, Recaptcha.
func LoadServerConfig() (*Config, error) {
	loader := appconfig.NewLoader(appconfig.Sections{
		Log:      true,
		Postgres: true,
		Redis:    true,
		Consul:   true,
		Pubsub:   true,
		Profiler: true,
	})
	loader.RegisterFlags(pflag.CommandLine)
	registerServiceFlags()
	// postgres, redis and pubsub secrets are marked by NewLoader.
	loader.MarkSecretPath(appconfig.GRPCConnSecretPaths("service.conn")...)
	loader.MarkSecret("voip.turn_secret")
	pflag.Parse()

	cfg := &Config{}
	if err := loader.Load(pflag.CommandLine, cfg); err != nil {
		return nil, err
	}

	loader.Watch(func(e fsnotify.Event) {
		slog.Info("config file changed", "name", e.Name)
		newCfg := &Config{}
		if err := loader.Viper().Unmarshal(newCfg); err != nil {
			slog.Error("config reload: unmarshal failed", "error", err)
			return
		}
		if err := newCfg.validate(); err != nil {
			slog.Error("config reload: validation failed", "error", err)
			return
		}
		*cfg = *newCfg
		subject.Store(&newCfg.Push.Web.Subject)
		slog.Info("config reloaded")
	})

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	subject.Store(&cfg.Push.Web.Subject)

	if cfg.Push.Web.Subject == "" {
		slog.Warn("config: push.web.subject is empty, direct web push is disabled")
	}

	return cfg, nil
}

// LoadMigrateConfig loads the minimal configuration required by the migrate command.
// Sections: Log, Postgres.
func LoadMigrateConfig() (*Config, error) {
	loader := appconfig.NewLoader(appconfig.Sections{
		Log:      true,
		Postgres: true,
	})
	loader.RegisterFlags(pflag.CommandLine)
	pflag.Parse()

	cfg := &Config{}
	if err := loader.Load(pflag.CommandLine, cfg); err != nil {
		return nil, err
	}

	if cfg.Postgres.DSN == "" {
		return nil, fmt.Errorf("config: postgres.dsn is required")
	}

	return cfg, nil
}

func registerServiceFlags() {
	pflag.String("service.addr", "localhost:8080", "gRPC listen address")
	appconfig.RegisterGRPCConnFlags(pflag.CommandLine, "service.conn", true)
	pflag.String("recaptcha.url", "https://www.google.com/recaptcha/api/siteverify", "Google reCAPTCHA siteverify URL")
	pflag.Duration("recaptcha.timeout", 5*time.Second, "Google reCAPTCHA siteverify request timeout")

	// list values: comma-separated in flags / env ; YAML list in the config file
	pflag.String("push.web.subject", "", "Web Push: VAPID subject, a mailto: or https: URI")
	pflag.String("push.web.key_clients", "im-delivery-service-client", "Web Push: mTLS peer names (CN or DNS SAN) allowed to read the VAPID private key")
	pflag.String("voip.proxy", "", "VoIP: SIP outbound proxy URI(s), e.g.: sip:sip.example.org:5061;transport=tls;lr")
	pflag.String("voip.registrar", "", "VoIP: SIP registrar URI, if differs from the proxy")
	pflag.Int32("voip.expires", 0, "VoIP: SIP registration expiration (seconds) requested by the client")
	pflag.String("voip.ws_uri", "", "VoIP: SIP over WebSocket URI, for WebRTC clients")
	pflag.Bool("voip.video", false, "VoIP: video calls enabled")
	pflag.String("voip.stun", "", "VoIP: STUN server URL(s)")
	pflag.String("voip.turn", "", "VoIP: TURN server URL(s)")
	pflag.String("voip.turn_secret", "", "VoIP: TURN REST API shared secret, to issue temporary credentials")
	pflag.Duration("voip.turn_ttl", 12*time.Hour, "VoIP: TURN temporary credentials lifetime")
	pflag.Duration("voip.secret_ttl", 48*time.Hour, "VoIP: SIP secret (password) lifetime ; rotated once half of it has elapsed")
	pflag.String("voip.srtp", "", "VoIP: SRTP policy (disabled|optional|mandatory)")
	pflag.String("voip.srtp_keying", "", "VoIP: SRTP keying method(s) (sdes|dtls), in the order of preference")
	pflag.String("voip.codecs", "", "VoIP: codec names, in the order of preference")
}

func (c *Config) validate() error {
	if c.Service.Addr == "" {
		return fmt.Errorf("config: service.addr is required")
	}
	if err := appconfig.ValidateGRPCConn("service.conn", c.Service.Connection); err != nil {
		return err
	}
	if c.Log.Level == "" {
		c.Log.Level = "info"
	}
	if c.Postgres.DSN == "" {
		return errors.New("config: postgres.dsn is required (use --postgres.dsn, POSTGRES_DSN, POSTGRES_DSN_FILE or a postgres.dsn systemd credential)")
	}
	if c.Redis.Addr == "" {
		return fmt.Errorf("config: redis.addr is required")
	}
	if c.Consul.Addr == "" {
		return fmt.Errorf("config: consul.addr is required")
	}

	if c.Recaptcha.Timeout <= 0 {
		return fmt.Errorf("config: recaptcha.timeout must be positive")
	}

	if u, err := url.Parse(c.Recaptcha.URL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("config: recaptcha.url must be an absolute http(s) URL")
	}
	if err := c.Voip.validate(); err != nil {
		return err
	}

	if err := c.Push.Web.validate(); err != nil {
		return err
	}
	if c.Pubsub.URL == "" {
		return errors.New("config: pubsub.url is required (use --pubsub.url, PUBSUB_URL, PUBSUB_URL_FILE or a pubsub.url systemd credential)")
	}
	if !strings.HasPrefix(c.Pubsub.URL, "amqp://") && !strings.HasPrefix(c.Pubsub.URL, "amqps://") {
		return fmt.Errorf("config: pubsub.url must start with amqp:// or amqps://")
	}
	return nil
}

func (c *PushWebConfig) validate() error {
	if c.Subject == "" {
		return nil
	}

	parsed, err := url.Parse(c.Subject)

	valid := err == nil && ((parsed.Scheme == "mailto" && parsed.Opaque != "") ||
		(parsed.Scheme == "https" && parsed.Host != ""))
	if !valid {
		return errors.New("config: push.web.subject must be a mailto: or https: URI")
	}

	return nil
}

func (c *VoipConfig) validate() error {
	switch strings.ToLower(c.SRTP) {
	case "", "disabled", "optional", "mandatory":
	default:
		return fmt.Errorf("config: voip.srtp must be one of: disabled, optional, mandatory")
	}
	for _, keying := range c.SRTPKeying {
		switch strings.ToLower(keying) {
		case "sdes", "dtls":
		default:
			return fmt.Errorf("config: voip.srtp_keying must be one of: sdes, dtls")
		}
	}
	if c.Expires < 0 {
		return fmt.Errorf("config: voip.expires must not be negative")
	}
	if c.SecretTTL <= 0 {
		return fmt.Errorf("config: voip.secret_ttl must be positive")
	}
	if len(c.TURN) > 0 && c.TURNSecret != "" && c.TURNTTL <= 0 {
		return fmt.Errorf("config: voip.turn_ttl must be positive")
	}
	return nil
}
