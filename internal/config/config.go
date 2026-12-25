package config

import (
	"fmt"
	"net"
	"os"
	"strings"
)

type Defaults struct {
	Email    string
	SMS      string
	WhatsApp string
	Push     string
}

type Config struct {
	Port        string
	DatabaseURL string
	// NexxauthURL is the base URL of the nexxauth service.
	NexxauthURL string
	// APIKey, when non-empty, is accepted on protected requests in X-Api-Key.
	// Set NEXXNOTIFY_API_KEY to the same value as nexxauth's NEXXNOTIFY_API_KEY.
	APIKey string
	// PublicKey is the PEM or Base64 Ed25519/RSA public key used to verify the
	// single-use tokens nexxauth signs.
	PublicKey string
	// AllowedIPs are the networks allowed to call protected endpoints
	// (NEXXNOTIFY_ALLOWED_IPS, e.g. "1.2.3.4,10.0.0.0/8"). Empty = no restriction.
	AllowedIPs []*net.IPNet
	Security   Security
	SMTP       SMTPConfig
	Resend     ResendConfig
	Twilio     TwilioConfig
	Infobip    InfobipConfig
	SES        SESConfig
	FCM        FCMConfig
	Defaults   Defaults
}

type Getenv func(string) string

func Load(getenv Getenv) (*Config, error) {
	cfg := &Config{
		Port:        envOr(getenv, "PORT", "8080"),
		DatabaseURL: envOr(getenv, "DATABASE_URL", "postgres://nexxnotify:nexxnotify@localhost:5433/nexxnotify?sslmode=disable"),
		NexxauthURL: strings.TrimRight(strings.TrimSpace(getenv("NEXXAUTH_URL")), "/"),
		APIKey:      strings.TrimSpace(getenv("NEXXNOTIFY_API_KEY")),
	}

	var errs []string

	cfg.AllowedIPs = parseNetworks(getenv("NEXXNOTIFY_ALLOWED_IPS"), "NEXXNOTIFY_ALLOWED_IPS", &errs)
	cfg.PublicKey = loadPublicKey(getenv, &errs)
	cfg.Security = loadSecurity(getenv, &errs)
	cfg.SMTP = loadSMTP(getenv, &errs)
	cfg.Resend = loadResend(getenv, &errs)
	cfg.Twilio = loadTwilio(getenv, &errs)
	cfg.Twilio.StatusCallbackURL = cfg.Security.TwilioStatusURL()
	cfg.Infobip = loadInfobip(getenv, &errs)
	cfg.SES = loadSES(getenv, &errs)
	cfg.FCM = loadFCM(getenv, &errs)
	cfg.Defaults = Defaults{
		Email:    strings.TrimSpace(getenv("DEFAULT_EMAIL_PROVIDER")),
		SMS:      strings.TrimSpace(getenv("DEFAULT_SMS_PROVIDER")),
		WhatsApp: strings.TrimSpace(getenv("DEFAULT_WHATSAPP_PROVIDER")),
		Push:     strings.TrimSpace(getenv("DEFAULT_PUSH_PROVIDER")),
	}

	if len(errs) > 0 {
		return nil, fmt.Errorf("invalid configuration:\n  - %s", strings.Join(errs, "\n  - "))
	}
	return cfg, nil
}

func envOr(getenv Getenv, key, fallback string) string {
	if v := strings.TrimSpace(getenv(key)); v != "" {
		return v
	}
	return fallback
}

func loadPublicKey(getenv Getenv, errs *[]string) string {
	if inline := strings.TrimSpace(getenv("NEXXNOTIFY_PUBLIC_KEY")); inline != "" {
		return inline
	}
	file := strings.TrimSpace(getenv("NEXXNOTIFY_PUBLIC_KEY_FILE"))
	if file == "" {
		return ""
	}
	data, err := os.ReadFile(file)
	if err != nil {
		*errs = append(*errs, fmt.Sprintf("NEXXNOTIFY_PUBLIC_KEY_FILE %q cannot be read: %v", file, err))
		return ""
	}
	return strings.TrimSpace(string(data))
}

// splitList splits a comma-separated value, dropping blanks.
func splitList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	return out
}
