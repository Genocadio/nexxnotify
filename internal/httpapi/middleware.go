package httpapi

import (
	"crypto/subtle"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

const maxBodyBytes = 1 << 20

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (s *Server) requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.log.Info("http_request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"client_ip", clientIP(r, s.trusted).String(),
			"request_id", middleware.GetReqID(r.Context()),
		)
	})
}

// requireAllowedIP limits protected routes to the allowed networks, judging
// the client by clientIP (forwarded addresses count only via trusted proxies).
func (s *Server) requireAllowedIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(s.allowedNets) == 0 {
			next.ServeHTTP(w, r)
			return
		}
		ip := clientIP(r, s.trusted)
		if ip == nil || !contains(s.allowedNets, ip) {
			s.log.Warn("rejected request: source address not allowed", "client_ip", ip.String(), "path", r.URL.Path)
			errJSON(w, http.StatusForbidden, "forbidden")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireAuth accepts a single-use token signed by nexxauth (Authorization:
// Bearer or X-Nexxauth-Token) or the static X-Api-Key. Why a request failed is
// logged, never returned.
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.verifier == nil && s.apiKey == "" {
			next.ServeHTTP(w, r) // dev mode: config.CheckProduction refuses this otherwise
			return
		}
		if token := bearerToken(r); token != "" && s.verifier != nil {
			s.serveWithToken(w, r, token, next)
			return
		}
		if s.apiKey != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Api-Key")), []byte(s.apiKey)) == 1 {
			next.ServeHTTP(w, r)
			return
		}
		s.log.Warn("rejected request: missing or invalid credentials", "path", r.URL.Path, "client_ip", clientIP(r, s.trusted).String())
		errJSON(w, http.StatusUnauthorized, "unauthorized")
	})
}

func (s *Server) serveWithToken(w http.ResponseWriter, r *http.Request, token string, next http.Handler) {
	claims, err := s.verifier.VerifyToken(token)
	if err != nil {
		s.log.Warn("rejected request: invalid token", "error", err, "path", r.URL.Path, "client_ip", clientIP(r, s.trusted).String())
		errJSON(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	first, err := s.tokenIDs.Claim(r.Context(), claims.JTI, time.Unix(claims.ExpiresAt, 0))
	if err != nil {
		s.log.Error("record token id", "error", err)
		errJSON(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if !first {
		s.log.Warn("rejected request: token replayed", "jti", claims.JTI, "path", r.URL.Path, "client_ip", clientIP(r, s.trusted).String())
		errJSON(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	next.ServeHTTP(w, r)
}

func bearerToken(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		if token := strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")); token != "" {
			return token
		}
	}
	return strings.TrimSpace(r.Header.Get("X-Nexxauth-Token"))
}
