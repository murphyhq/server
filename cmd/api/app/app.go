package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/murphyhq/server/cmd/api/router"
	"github.com/murphyhq/server/internal/httpserver"
	idempotencystore "github.com/murphyhq/server/internal/idempotency/store"
	"github.com/murphyhq/server/internal/lifecycle"
	ratelimitstore "github.com/murphyhq/server/internal/ratelimit/store"
	"github.com/murphyhq/server/services/catalog"
	catalogdb "github.com/murphyhq/server/services/catalog/db"
	"github.com/murphyhq/server/services/connections"
	connectionsdb "github.com/murphyhq/server/services/connections/db"
	"github.com/murphyhq/server/services/escalation"
	escalationdb "github.com/murphyhq/server/services/escalation/db"
	"github.com/murphyhq/server/services/incidents"
	incidentsdb "github.com/murphyhq/server/services/incidents/db"
	"github.com/murphyhq/server/services/notifications"
	notificationsdb "github.com/murphyhq/server/services/notifications/db"
	"github.com/murphyhq/server/services/notifications/providers/webhook"
	"github.com/murphyhq/server/services/oncall"
	oncalldb "github.com/murphyhq/server/services/oncall/db"
	"github.com/murphyhq/server/services/people"
	peopledb "github.com/murphyhq/server/services/people/db"
	"github.com/murphyhq/server/services/people/providers/oidc"
)

type Settings struct {
	Addr                     string         `env:"API_ADDR" default:":8080"`
	CatalogDatabaseURL       string         `env:"CATALOG_DATABASE_URL" required:"true"`
	IncidentsDatabaseURL     string         `env:"INCIDENTS_DATABASE_URL" required:"true"`
	PeopleDatabaseURL        string         `env:"PEOPLE_DATABASE_URL" required:"true"`
	OnCallDatabaseURL        string         `env:"ONCALL_DATABASE_URL" required:"true"`
	EscalationDatabaseURL    string         `env:"ESCALATION_DATABASE_URL" required:"true"`
	NotificationsDatabaseURL string         `env:"NOTIFICATIONS_DATABASE_URL" required:"true"`
	ConnectionsDatabaseURL   string         `env:"CONNECTIONS_DATABASE_URL" required:"true"`
	IdempotencyStoreURL      string         `env:"IDEMPOTENCY_STORE_URL" required:"true"`
	IntegrationKeySecrets    string         `env:"INTEGRATION_KEY_SECRETS" required:"true"`
	WebhookPublicKeys        string         `env:"WEBHOOK_PUBLIC_KEYS" required:"true"`
	EscalationMinimumDelay   time.Duration  `env:"ESCALATION_MINIMUM_DELAY" default:"1m"`
	CORSOrigins              []string       `env:"CORS_ORIGINS" validate:"base-url"`
	PublicURL                string         `env:"PUBLIC_URL" required:"true" validate:"base-url"`
	OIDCIssuer               string         `env:"OIDC_ISSUER" validate:"http-url"`
	OIDCBackchannelURL       string         `env:"OIDC_BACKCHANNEL_URL" validate:"http-url"`
	OIDCClientID             string         `env:"OIDC_CLIENT_ID"`
	OIDCClientSecret         string         `env:"OIDC_CLIENT_SECRET"`
	AllowPasswords           bool           `env:"ALLOW_PASSWORDS"`
	RateLimitStoreURL        string         `env:"RATE_LIMIT_STORE_URL" required:"true"`
	TrustedProxies           []netip.Prefix `env:"TRUSTED_PROXIES"`
	BrowserSessionIdle       time.Duration  `env:"BROWSER_SESSION_IDLE_TIMEOUT" default:"24h"`
	BrowserSessionAbsolute   time.Duration  `env:"BROWSER_SESSION_ABSOLUTE_TIMEOUT" default:"720h"`
	AppSessionIdle           time.Duration  `env:"APP_SESSION_IDLE_TIMEOUT" default:"5040h"`
	AppSessionAbsolute       time.Duration  `env:"APP_SESSION_ABSOLUTE_TIMEOUT" default:"43800h"`
	InitialAdminEmail        string         `env:"INITIAL_ADMIN_EMAIL"`
	InitialAdminPassword     string         `env:"INITIAL_ADMIN_PASSWORD"`
	AppScheme                string         `env:"APP_SCHEME" default:"murphy"`
	AllowedEmailDomains      []string       `env:"ALLOWED_EMAIL_DOMAINS"`
}

type App struct {
	Handler   http.Handler
	Ready     []lifecycle.Check
	resources lifecycle.Resources
	addr      string
	cors      httpserver.CORS
}

func New(ctx context.Context, s Settings) (_ *App, err error) {
	a := &App{addr: s.Addr, cors: s.CORS()}
	defer func() {
		if err != nil {
			a.Close()
		}
	}()

	catalogStorage, err := catalogdb.Open(ctx, s.CatalogDatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("MURPHY_CATALOG_DATABASE_URL: %w", err)
	}
	a.resources.Add(catalogStorage.Close, catalogStorage.Ping)

	incidentsStorage, err := incidentsdb.Open(ctx, s.IncidentsDatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("MURPHY_INCIDENTS_DATABASE_URL: %w", err)
	}
	a.resources.Add(incidentsStorage.Close, incidentsStorage.Ping)

	peopleStorage, err := peopledb.Open(ctx, s.PeopleDatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("MURPHY_PEOPLE_DATABASE_URL: %w", err)
	}
	a.resources.Add(peopleStorage.Close, peopleStorage.Ping)

	oncallStorage, err := oncalldb.Open(ctx, s.OnCallDatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("MURPHY_ONCALL_DATABASE_URL: %w", err)
	}
	a.resources.Add(oncallStorage.Close, oncallStorage.Ping)

	escalationStorage, err := escalationdb.Open(ctx, s.EscalationDatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("MURPHY_ESCALATION_DATABASE_URL: %w", err)
	}
	a.resources.Add(escalationStorage.Close, escalationStorage.Ping)

	notificationsStorage, err := notificationsdb.Open(ctx, s.NotificationsDatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("MURPHY_NOTIFICATIONS_DATABASE_URL: %w", err)
	}
	a.resources.Add(notificationsStorage.Close, notificationsStorage.Ping)

	connectionsStorage, err := connectionsdb.Open(ctx, s.ConnectionsDatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("MURPHY_CONNECTIONS_DATABASE_URL: %w", err)
	}
	a.resources.Add(connectionsStorage.Close, connectionsStorage.Ping)

	keys, err := idempotencystore.Open(ctx, s.IdempotencyStoreURL)
	if err != nil {
		return nil, fmt.Errorf("MURPHY_IDEMPOTENCY_STORE_URL: %w", err)
	}
	a.resources.Add(func() { _ = keys.Close() }, keys.Ping)

	keyring, err := catalog.ParseKeyring(s.IntegrationKeySecrets)
	if err != nil {
		return nil, fmt.Errorf("MURPHY_INTEGRATION_KEY_SECRETS: %w", err)
	}

	publicKeys, err := webhook.ParsePublicKeys(s.WebhookPublicKeys)
	if err != nil {
		return nil, fmt.Errorf("MURPHY_WEBHOOK_PUBLIC_KEYS: %w", err)
	}

	provider, err := identityProvider(s)
	if err != nil {
		return nil, err
	}
	limits, err := ratelimitstore.Open(ctx, s.RateLimitStoreURL)
	if err != nil {
		return nil, fmt.Errorf("MURPHY_RATE_LIMIT_STORE_URL: %w", err)
	}
	a.resources.Add(func() { _ = limits.Close() }, limits.Ping)

	catalogService := catalog.New(catalogStorage, keyring)
	peopleService := people.New(peopleStorage)
	auth := people.NewAuth(peopleStorage, provider, limits, people.AuthSettings{
		BrowserSessions:      people.SessionTimeouts{Idle: s.BrowserSessionIdle, Absolute: s.BrowserSessionAbsolute},
		AppSessions:          people.SessionTimeouts{Idle: s.AppSessionIdle, Absolute: s.AppSessionAbsolute},
		InitialAdminEmail:    s.InitialAdminEmail,
		ReturnOrigins:        append([]string{s.PublicURL}, s.CORSOrigins...),
		PublicURL:            s.PublicURL,
		AppScheme:            s.AppScheme,
		AllowedEmailDomains:  s.AllowedEmailDomains,
		PasswordsAllowed:     provider == nil || s.AllowPasswords,
		InitialAdminPassword: s.InitialAdminPassword,
	})
	oncallService := oncall.New(oncallStorage, peopleService)
	escalationService := escalation.New(escalationStorage, peopleService, oncallService, catalogService, s.EscalationMinimumDelay)
	incidentsService := incidents.New(incidentsStorage, catalogService, escalationService, peopleService)
	a.Handler, err = router.New(router.Services{
		Catalog:        catalogService,
		Connections:    connections.New(connectionsStorage),
		Incidents:      incidentsService,
		People:         peopleService,
		OnCall:         oncallService,
		Escalation:     escalationService,
		Notifications:  notifications.New(notificationsStorage, escalationService, oncallService, peopleService, limits),
		PublicKeys:     publicKeys,
		Auth:           auth,
		SecureCookies:  strings.HasPrefix(s.PublicURL, "https://"),
		TrustedProxies: s.TrustedProxies,
	}, keys)
	if err != nil {
		return nil, err
	}
	a.Ready = a.resources.Checks()
	return a, nil
}

func (a *App) Close() {
	a.resources.Close()
}

func (s Settings) CORS() httpserver.CORS {
	return httpserver.CORS{
		Origins:       s.CORSOrigins,
		Methods:       []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"},
		AllowHeaders:  []string{"Authorization", "Content-Type", "Idempotency-Key"},
		ExposeHeaders: []string{"Idempotent-Replayed"},
		Credentials:   true,
	}
}

func identityProvider(s Settings) (people.Provider, error) {
	set := []bool{s.OIDCIssuer != "", s.OIDCClientID != "", s.OIDCClientSecret != ""}
	if !slices.Contains(set, true) {
		return nil, nil
	}
	if slices.Contains(set, false) {
		return nil, errors.New("MURPHY_OIDC_ISSUER, MURPHY_OIDC_CLIENT_ID and MURPHY_OIDC_CLIENT_SECRET: set all three, or none to sign in with passwords only")
	}
	return oidc.New(oidc.Config{
		Issuer:         s.OIDCIssuer,
		BackchannelURL: s.OIDCBackchannelURL,
		ClientID:       s.OIDCClientID,
		ClientSecret:   s.OIDCClientSecret,
		RedirectURL:    s.PublicURL + "/v1/auth/callback",
	}), nil
}

func (a *App) Serve(ctx context.Context, shutdownTimeout time.Duration) error {
	return httpserver.New(httpserver.Config{Addr: a.addr, ShutdownTimeout: shutdownTimeout, CORS: a.cors}, a.Handler).Serve(ctx)
}
