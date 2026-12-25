package config

import (
	"encoding/base64"
	"net"
	"strings"
	"testing"
)

var testKey = base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

func loadEnv(t *testing.T, env map[string]string) (*Config, error) {
	t.Helper()
	return Load(func(k string) string { return env[k] })
}

func TestCheckProduction(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{"no auth and no key", map[string]string{}, "NEXXNOTIFY_PUBLIC_KEY"},
		{"auth but no key", map[string]string{"NEXXNOTIFY_API_KEY": "k"}, "NEXXNOTIFY_ENCRYPTION_KEY"},
		{"key but no auth", map[string]string{"NEXXNOTIFY_ENCRYPTION_KEY": testKey}, "NEXXNOTIFY_API_KEY"},
		{"api key and key", map[string]string{"NEXXNOTIFY_API_KEY": "k", "NEXXNOTIFY_ENCRYPTION_KEY": testKey}, ""},
		{"public key and key", map[string]string{"NEXXNOTIFY_PUBLIC_KEY": "pk", "NEXXNOTIFY_ENCRYPTION_KEY": testKey}, ""},
		{"dev mode allows both missing", map[string]string{"NEXXNOTIFY_DEV_MODE": "true"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadEnv(t, tt.env)
			if err != nil {
				t.Fatal(err)
			}
			err = cfg.CheckProduction()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want it to mention %s", err, tt.wantErr)
			}
		})
	}
}

func TestLoadSecurityRejectsBadValues(t *testing.T) {
	tests := []struct {
		name, key, value, want string
	}{
		{"short encryption key", "NEXXNOTIFY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("short")), "NEXXNOTIFY_ENCRYPTION_KEY"},
		{"bad trusted proxy", "NEXXNOTIFY_TRUSTED_PROXIES", "10.0.0.0/8,proxy.local", "NEXXNOTIFY_TRUSTED_PROXIES"},
		{"bad allowed ip", "NEXXNOTIFY_ALLOWED_IPS", "1.2.3.400", "NEXXNOTIFY_ALLOWED_IPS"},
		{"public url without scheme", "NEXXNOTIFY_PUBLIC_URL", "notify.example.com", "NEXXNOTIFY_PUBLIC_URL"},
		{"callback url without secret", "NEXXAUTH_CALLBACK_URL", "https://auth.example.com/cb", "NEXXAUTH_CALLBACK_SECRET"},
		{"unreadable public key file", "NEXXNOTIFY_PUBLIC_KEY_FILE", "/does/not/exist.pem", "NEXXNOTIFY_PUBLIC_KEY_FILE"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadEnv(t, map[string]string{tt.key: tt.value})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to mention %s", err, tt.want)
			}
		})
	}
}

func TestLoadSecurity(t *testing.T) {
	cfg, err := loadEnv(t, map[string]string{
		"NEXXNOTIFY_TRUSTED_PROXIES":          "10.0.0.0/8, 192.168.1.5",
		"NEXXNOTIFY_ALLOWED_IPS":              "203.0.113.7",
		"NEXXNOTIFY_ENCRYPTION_KEY":           testKey,
		"NEXXNOTIFY_PREVIOUS_ENCRYPTION_KEYS": testKey,
		"NEXXNOTIFY_PUBLIC_URL":               "https://notify.example.com/",
		"NEXXAUTH_CALLBACK_URL":               "https://auth.example.com/integrations/nexxnotify/delivery-status",
		"NEXXAUTH_CALLBACK_SECRET":            "new, old",
	})
	if err != nil {
		t.Fatal(err)
	}
	sec := cfg.Security
	if len(sec.TrustedProxies) != 2 || !sec.TrustedProxies[1].Contains(net.ParseIP("192.168.1.5")) {
		t.Fatalf("trusted proxies = %v", sec.TrustedProxies)
	}
	if len(cfg.AllowedIPs) != 1 || !cfg.AllowedIPs[0].Contains(net.ParseIP("203.0.113.7")) {
		t.Fatalf("allowed ips = %v", cfg.AllowedIPs)
	}
	if len(sec.EncryptionKey) != 32 || len(sec.PreviousEncryptionKeys) != 1 {
		t.Fatalf("keys = %d bytes, %d previous", len(sec.EncryptionKey), len(sec.PreviousEncryptionKeys))
	}
	if got := cfg.Twilio.StatusCallbackURL; got != "https://notify.example.com/providers/twilio/status" {
		t.Fatalf("twilio status url = %q", got)
	}
	if len(sec.CallbackSecrets) != 2 || sec.CallbackSecrets[0] != "new" {
		t.Fatalf("callback secrets = %v", sec.CallbackSecrets)
	}
	if _, err := sec.Box(); err != nil {
		t.Fatalf("box: %v", err)
	}
}

func TestDevModeBoxWorksWithoutKey(t *testing.T) {
	box, err := Security{DevMode: true}.Box()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := box.Seal([]byte("x")); err != nil {
		t.Fatal(err)
	}
}
