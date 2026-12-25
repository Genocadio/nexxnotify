package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/nexxserve/nexxnotify/internal/secrets"
)

// TwilioStatusPath is where Twilio posts delivery reports.
const TwilioStatusPath = "/providers/twilio/status"

// devEncryptionKey seals provider credentials in dev mode when no key is set.
// It is public, so dev mode must never hold real credentials.
const devEncryptionKey = "nexxnotify-dev-only-insecure-key"

// Security holds the settings that protect the service and its data.
type Security struct {
	// DevMode (NEXXNOTIFY_DEV_MODE=true) allows running without authentication
	// and without an encryption key. Never set it in production.
	DevMode bool
	// TrustedProxies are the IPs/CIDRs of reverse proxies whose
	// X-Forwarded-For is believed. Empty: the connection's address is used.
	TrustedProxies []*net.IPNet
	// EncryptionKey seals provider credentials; PreviousEncryptionKeys still
	// open values sealed before a rotation.
	EncryptionKey          []byte
	PreviousEncryptionKeys [][]byte
	// PublicURL is this service's public base URL, used for provider
	// callbacks (Twilio delivery reports). Empty: no provider callbacks.
	PublicURL string
	// CallbackURL and CallbackSecrets push delivery-status changes to nexxauth.
	// Empty URL: nexxauth polls GET /sends/{id} instead.
	CallbackURL     string
	CallbackSecrets []string
}

// TwilioStatusURL is the delivery-report URL given to Twilio, or "" when no
// public URL is configured.
func (s Security) TwilioStatusURL() string {
	if s.PublicURL == "" {
		return ""
	}
	return s.PublicURL + TwilioStatusPath
}

// Box returns the cipher for provider credentials, falling back to a fixed
// development key in dev mode.
func (s Security) Box() (*secrets.Box, error) {
	key := s.EncryptionKey
	if key == nil {
		key = []byte(devEncryptionKey)
	}
	return secrets.New(key, s.PreviousEncryptionKeys...)
}

func loadSecurity(getenv Getenv, errs *[]string) Security {
	sec := Security{DevMode: strings.EqualFold(strings.TrimSpace(getenv("NEXXNOTIFY_DEV_MODE")), "true")}
	sec.TrustedProxies = parseNetworks(getenv("NEXXNOTIFY_TRUSTED_PROXIES"), "NEXXNOTIFY_TRUSTED_PROXIES", errs)
	sec.EncryptionKey = loadKey(getenv("NEXXNOTIFY_ENCRYPTION_KEY"), "NEXXNOTIFY_ENCRYPTION_KEY", errs)
	for i, raw := range splitList(getenv("NEXXNOTIFY_PREVIOUS_ENCRYPTION_KEYS")) {
		name := fmt.Sprintf("NEXXNOTIFY_PREVIOUS_ENCRYPTION_KEYS[%d]", i+1)
		if key := loadKey(raw, name, errs); key != nil {
			sec.PreviousEncryptionKeys = append(sec.PreviousEncryptionKeys, key)
		}
	}
	sec.PublicURL = loadBaseURL(getenv("NEXXNOTIFY_PUBLIC_URL"), "NEXXNOTIFY_PUBLIC_URL", errs)
	sec.CallbackURL = loadBaseURL(getenv("NEXXAUTH_CALLBACK_URL"), "NEXXAUTH_CALLBACK_URL", errs)
	sec.CallbackSecrets = splitList(getenv("NEXXAUTH_CALLBACK_SECRET"))
	if sec.CallbackURL != "" && len(sec.CallbackSecrets) == 0 {
		*errs = append(*errs, "NEXXAUTH_CALLBACK_URL is set but NEXXAUTH_CALLBACK_SECRET is missing")
	}
	return sec
}

func loadKey(raw, name string, errs *[]string) []byte {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	key, err := secrets.ParseKey(raw)
	if err != nil {
		*errs = append(*errs, fmt.Sprintf("%s: %v (generate one with: openssl rand -base64 32)", name, err))
		return nil
	}
	return key
}

func loadBaseURL(raw, name string, errs *[]string) string {
	clean := strings.TrimRight(strings.TrimSpace(raw), "/")
	if clean == "" {
		return ""
	}
	u, err := url.Parse(clean)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		*errs = append(*errs, fmt.Sprintf("%s %q is not an http(s) URL", name, clean))
		return ""
	}
	return clean
}

// parseNetworks parses a comma-separated list of IPs and CIDRs; an invalid
// entry is a configuration error, never silently skipped.
func parseNetworks(raw, name string, errs *[]string) []*net.IPNet {
	var out []*net.IPNet
	for _, entry := range splitList(raw) {
		ipNet, err := ParseIPOrCIDR(entry)
		if err != nil {
			*errs = append(*errs, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		out = append(out, ipNet)
	}
	return out
}

// ParseIPOrCIDR parses "10.0.0.0/8" or a single address ("1.2.3.4" = /32).
func ParseIPOrCIDR(entry string) (*net.IPNet, error) {
	entry = strings.TrimSpace(entry)
	if !strings.Contains(entry, "/") {
		ip := net.ParseIP(entry)
		if ip == nil {
			return nil, fmt.Errorf("%q is not an IP address", entry)
		}
		bits := 128
		if ip.To4() != nil {
			ip, bits = ip.To4(), 32
		}
		return &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)}, nil
	}
	_, ipNet, err := net.ParseCIDR(entry)
	if err != nil {
		return nil, fmt.Errorf("%q is not a CIDR range", entry)
	}
	return ipNet, nil
}

// CheckProduction refuses settings that are unsafe outside development: no
// way to authenticate callers, or no key for provider credentials.
func (c *Config) CheckProduction() error {
	if c.Security.DevMode {
		return nil
	}
	var errs []string
	if c.APIKey == "" && c.PublicKey == "" {
		errs = append(errs, "set NEXXNOTIFY_PUBLIC_KEY (nexxauth's signing key) and/or NEXXNOTIFY_API_KEY: without one every caller is trusted")
	}
	if c.Security.EncryptionKey == nil {
		errs = append(errs, "set NEXXNOTIFY_ENCRYPTION_KEY (openssl rand -base64 32): it encrypts provider credentials")
	}
	if len(errs) == 0 {
		return nil
	}
	return errors.New("refusing to start outside dev mode (NEXXNOTIFY_DEV_MODE=true):\n  - " + strings.Join(errs, "\n  - "))
}
