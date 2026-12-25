package httpapi

import (
	"net"
	"net/http"
	"strings"
)

// clientIP is the address of the client behind any trusted proxies.
//
// The connection's own address is used unless it is a trusted proxy. Then
// X-Forwarded-For is read from the right, skipping trusted proxies: the first
// other address is the client, as recorded by the last proxy we trust. Entries
// further left were written by the client and could be anything, so they are
// never used. X-Real-IP and True-Client-IP are ignored.
func clientIP(r *http.Request, trusted []*net.IPNet) net.IP {
	remote := parseHost(r.RemoteAddr)
	if remote == nil || !contains(trusted, remote) {
		return remote
	}
	hops := forwardedFor(r.Header.Values("X-Forwarded-For"))
	for i := len(hops) - 1; i >= 0; i-- {
		ip := net.ParseIP(hops[i])
		if ip == nil {
			return remote // a malformed hop: stop at what we can vouch for
		}
		if !contains(trusted, ip) {
			return ip
		}
	}
	return remote
}

func forwardedFor(headers []string) []string {
	var hops []string
	for _, h := range headers {
		for _, part := range strings.Split(h, ",") {
			if hop := strings.TrimSpace(part); hop != "" {
				hops = append(hops, hop)
			}
		}
	}
	return hops
}

func parseHost(addr string) net.IP {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	return net.ParseIP(host)
}

func contains(nets []*net.IPNet, ip net.IP) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
