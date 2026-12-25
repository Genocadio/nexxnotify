package httpapi_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nexxserve/nexxnotify/internal/config"
	"github.com/nexxserve/nexxnotify/internal/httpapi"
	"github.com/nexxserve/nexxnotify/internal/provider"
)

func mustNets(t *testing.T, entries ...string) []*net.IPNet {
	t.Helper()
	var out []*net.IPNet
	for _, e := range entries {
		n, err := config.ParseIPOrCIDR(e)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

func TestIntegration_APIKey(t *testing.T) {
	env := setupTestEnvWith(t, func(o *httpapi.Options) { o.APIKey = "secret-key" })

	tests := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"no key", nil, 401},
		{"wrong key", map[string]string{"X-Api-Key": "nope"}, 401},
		{"right key", map[string]string{"X-Api-Key": "secret-key"}, 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, body := doReqWith(t, env, "GET", "/providers", nil, tt.headers)
			if code != tt.want {
				t.Fatalf("status = %d, want %d", code, tt.want)
			}
			if code == 401 && body["error"] != "unauthorized" {
				t.Fatalf("401 body explains too much: %v", body)
			}
		})
	}
	if code, _ := doReq(t, env, "GET", "/healthz", nil); code != 200 {
		t.Fatalf("healthz needs no key, got %d", code)
	}
}

func TestIntegration_SignedTokenIsSingleUse(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	// Two servers share the database, as two instances would.
	first := setupTestEnvWith(t, func(o *httpapi.Options) { o.PublicKey = pemKey })
	second := setupTestEnvWith(t, func(o *httpapi.Options) { o.PublicKey = pemKey })

	token := signToken(t, priv, uuid.NewString())
	auth := map[string]string{"Authorization": "Bearer " + token}
	if code, _ := doReqWith(t, first, "GET", "/providers", nil, auth); code != 200 {
		t.Fatalf("first use: %d", code)
	}
	if code, _ := doReqWith(t, second, "GET", "/providers", nil, auth); code != 401 {
		t.Fatalf("replay on another instance: %d, want 401", code)
	}
	if code, _ := doReqWith(t, first, "GET", "/providers", nil, auth); code != 401 {
		t.Fatalf("replay on the same instance: %d, want 401", code)
	}
}

func signToken(t *testing.T, priv ed25519.PrivateKey, jti string) string {
	t.Helper()
	enc := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	now := time.Now().Unix()
	input := enc(map[string]string{"alg": "EdDSA", "typ": "JWT"}) + "." +
		enc(map[string]any{"iss": "nexxauth", "aud": "nexxnotify", "jti": jti, "iat": now, "exp": now + 60})
	return input + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(input)))
}

func TestIntegration_AllowlistIgnoresSpoofedForwardedFor(t *testing.T) {
	spoofed := map[string]string{"X-Forwarded-For": "10.9.9.9", "X-Real-IP": "10.9.9.9"}

	direct := setupTestEnvWith(t, func(o *httpapi.Options) { o.AllowedIPs = mustNets(t, "10.9.9.9") })
	if code, _ := doReqWith(t, direct, "GET", "/providers", nil, spoofed); code != 403 {
		t.Fatalf("spoofed header from an untrusted caller: %d, want 403", code)
	}

	// Behind a trusted proxy (the test client on loopback), the hop it records counts.
	proxied := setupTestEnvWith(t, func(o *httpapi.Options) {
		o.AllowedIPs = mustNets(t, "10.9.9.9")
		o.TrustedProxies = mustNets(t, "127.0.0.0/8")
	})
	if code, _ := doReqWith(t, proxied, "GET", "/providers", nil, map[string]string{"X-Forwarded-For": "10.9.9.9"}); code != 200 {
		t.Fatalf("client recorded by a trusted proxy: %d, want 200", code)
	}
	if code, _ := doReqWith(t, proxied, "GET", "/providers", nil, map[string]string{"X-Forwarded-For": "10.9.9.9, 198.51.100.1"}); code != 403 {
		t.Fatalf("client-written hop: %d, want 403", code)
	}
}

func TestNewServerRefusesUnusableKey(t *testing.T) {
	_, err := httpapi.NewServer(httpapi.Options{
		Log:       slog.New(slog.NewJSONHandler(io.Discard, nil)),
		Registry:  provider.NewRegistry(nil, nil),
		PublicKey: "-----BEGIN PUBLIC KEY-----\nbm90IGEga2V5\n-----END PUBLIC KEY-----",
	})
	if err == nil {
		t.Fatal("a broken public key started an open server")
	}
}

func TestNewServerRefusesWithoutAuthInProduction(t *testing.T) {
	_, err := httpapi.NewServer(httpapi.Options{
		Log:      slog.New(slog.NewJSONHandler(io.Discard, nil)),
		Registry: provider.NewRegistry(nil, nil),
		DevMode:  false,
	})
	if err == nil {
		t.Fatal("an unauthenticated server started outside dev mode")
	}
}
