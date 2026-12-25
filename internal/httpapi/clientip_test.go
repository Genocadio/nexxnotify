package httpapi

import (
	"net"
	"net/http/httptest"
	"testing"

	"github.com/nexxserve/nexxnotify/internal/config"
)

func networks(t *testing.T, entries ...string) []*net.IPNet {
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

func TestClientIP(t *testing.T) {
	proxies := networks(t, "10.0.0.0/8")
	tests := []struct {
		name    string
		remote  string
		xff     []string
		trusted []*net.IPNet
		want    string
	}{
		{"no proxies: forwarded header ignored", "203.0.113.9:5000", []string{"10.9.9.9"}, nil, "203.0.113.9"},
		{"untrusted caller cannot spoof", "203.0.113.9:5000", []string{"10.9.9.9"}, proxies, "203.0.113.9"},
		{"trusted proxy: client is the hop it recorded", "10.0.0.2:5000", []string{"198.51.100.7"}, proxies, "198.51.100.7"},
		{"client-written hops on the left are ignored", "10.0.0.2:5000", []string{"10.9.9.9, 198.51.100.7"}, proxies, "198.51.100.7"},
		{"chain of trusted proxies is skipped", "10.0.0.2:5000", []string{"198.51.100.7, 10.0.0.5"}, proxies, "198.51.100.7"},
		{"several headers are one list", "10.0.0.2:5000", []string{"1.1.1.1", "198.51.100.7"}, proxies, "198.51.100.7"},
		{"malformed hop stops at the proxy", "10.0.0.2:5000", []string{"198.51.100.7, garbage"}, proxies, "10.0.0.2"},
		{"only proxies: the proxy itself", "10.0.0.2:5000", []string{"10.0.0.3"}, proxies, "10.0.0.2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tt.remote
			for _, h := range tt.xff {
				r.Header.Add("X-Forwarded-For", h)
			}
			r.Header.Set("X-Real-IP", "10.9.9.9")
			if got := clientIP(r, tt.trusted); got.String() != tt.want {
				t.Fatalf("clientIP = %s, want %s", got, tt.want)
			}
		})
	}
}
