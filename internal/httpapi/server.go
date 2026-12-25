package httpapi

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nexxserve/nexxnotify/internal/auth"
	"github.com/nexxserve/nexxnotify/internal/config"
	db "github.com/nexxserve/nexxnotify/internal/db"
	"github.com/nexxserve/nexxnotify/internal/notifyconfig"
	"github.com/nexxserve/nexxnotify/internal/provider"
	"github.com/nexxserve/nexxnotify/internal/secrets"
	"github.com/nexxserve/nexxnotify/internal/sends"
)

// Options configures the HTTP API.
type Options struct {
	Log      *slog.Logger
	Registry *provider.Registry
	Pool     *pgxpool.Pool
	// Box encrypts provider credentials stored in profiles.
	Box *secrets.Box
	// APIKey and PublicKey authenticate callers. DevMode allows running with
	// neither (development only); production refuses to start that way.
	DevMode   bool
	APIKey    string
	PublicKey string
	// AllowedIPs limits protected routes to these networks when set.
	AllowedIPs []*net.IPNet
	// TrustedProxies are the proxies whose X-Forwarded-For is believed.
	TrustedProxies []*net.IPNet
	// TwilioStatusURL is the public URL Twilio posts delivery reports to;
	// empty disables the route. TwilioAuthToken checks reports on messages
	// sent with the environment's Twilio account.
	TwilioStatusURL string
	TwilioAuthToken string
	// NotifyNexxauth queues a status callback when a delivery report changes
	// a result.
	NotifyNexxauth bool
}

// Server serves the API.
type Server struct {
	log         *slog.Logger
	registry    *provider.Registry
	pool        *pgxpool.Pool
	queries     *db.Queries
	config      *notifyconfig.Store
	sends       *sends.Store
	tokenIDs    *auth.TokenIDs
	apiKey      string
	verifier    *auth.Verifier
	allowedNets []*net.IPNet
	trusted     []*net.IPNet
	twilio      twilioReports
	notify      bool
}

type twilioReports struct {
	statusURL string
	authToken string
}

// NewServer builds the API handler. A public key or API key that cannot be
// used is an error, never a reason to run unauthenticated.
func NewServer(opts Options) (http.Handler, error) {
	queries := db.New(opts.Pool)
	s := &Server{
		log:         opts.Log,
		registry:    opts.Registry,
		pool:        opts.Pool,
		queries:     queries,
		config:      notifyconfig.NewStore(opts.Pool, opts.Box),
		sends:       sends.NewStore(queries),
		tokenIDs:    auth.NewTokenIDs(queries),
		apiKey:      strings.TrimSpace(opts.APIKey),
		allowedNets: opts.AllowedIPs,
		trusted:     opts.TrustedProxies,
		twilio:      twilioReports{statusURL: opts.TwilioStatusURL, authToken: opts.TwilioAuthToken},
		notify:      opts.NotifyNexxauth,
	}
	if key := firstNonEmpty(opts.PublicKey, opts.APIKey); key != "" {
		v, err := auth.NewVerifier(key)
		if err != nil {
			return nil, fmt.Errorf("token verifier: %w", err)
		}
		s.verifier = v
	}
	if !opts.DevMode && s.apiKey == "" && s.verifier == nil {
		return nil, fmt.Errorf("refusing to run without authentication outside dev mode")
	}
	return s.routes(), nil
}

func (s *Server) routes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(s.requestLogger)
	r.Use(limitBody)
	r.Use(middleware.Timeout(20 * time.Second))
	r.Use(middleware.Recoverer)

	// Public: load-balancer checks, and provider callbacks that carry their own signature.
	r.Get("/healthz", s.handleHealthz)
	if s.twilio.statusURL != "" {
		r.Post(config.TwilioStatusPath, s.handleTwilioStatus)
	}

	r.Group(func(r chi.Router) {
		r.Use(s.requireAllowedIP) // cheapest rejection first
		r.Use(s.requireAuth)

		r.Get("/providers", s.handleProviders)
		r.Route("/countries", s.countryRoutes)
		r.Route("/carriers", s.carrierRoutes)
		r.Route("/pricing", s.pricingRoutes)
		r.Route("/flows", s.flowRoutes)
		r.Route("/admin", s.adminRoutes) // managed by nexxauth only
		r.Post("/send", s.handleSend)
		r.Get("/sends/{id}", s.handleGetSend)
	})
	return r
}

func (s *Server) countryRoutes(r chi.Router) {
	r.Get("/", s.listCountries)
	r.Post("/", s.createCountry)
	r.Get("/{code}", s.getCountry)
	r.Delete("/{code}", s.deleteCountry)
}

func (s *Server) carrierRoutes(r chi.Router) {
	r.Get("/", s.listCarriers)
	r.Post("/", s.createCarrier)
	r.Get("/{id}", s.getCarrier)
	r.Delete("/{id}", s.deleteCarrier)
}

func (s *Server) pricingRoutes(r chi.Router) {
	r.Get("/", s.listPricing)
	r.Post("/", s.createPricing)
	r.Get("/{id}", s.getPricing)
	r.Delete("/{id}", s.deletePricing)
	r.Post("/{id}/tiers", s.addTier)
	r.Delete("/{id}/tiers/{tierId}", s.deleteTier)
}

func (s *Server) flowRoutes(r chi.Router) {
	r.Get("/", s.listFlows)
	r.Post("/", s.createFlow)
	r.Get("/{id}", s.getFlow)
	r.Put("/{id}", s.updateFlow)
	r.Delete("/{id}", s.deleteFlow)
	r.Post("/{id}/channels", s.upsertFlowChannel)
	r.Delete("/{id}/channels/{channelId}", s.deleteFlowChannel)
}

func (s *Server) adminRoutes(r chi.Router) {
	r.Get("/config", s.handleGetAdminConfig)
	r.Put("/channels/{channel}", s.handlePutChannelSetting)
	r.Post("/profiles", s.handleUpsertProfile)
	r.Delete("/profiles/{id}", s.handleDeleteProfile)
	r.Get("/tenants/{tenantId}/policy", s.handleGetTenantPolicy)
	r.Put("/tenants/{tenantId}/policy", s.handlePutTenantPolicy)
	r.Post("/test-send", s.handleTestSend)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}
