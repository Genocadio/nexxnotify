package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/nexxserve/nexxnotify/internal/notifyconfig"
)

type configSnapshot struct {
	Scope           string                        `json:"scope"`
	TenantID        *string                       `json:"tenant_id,omitempty"`
	Policy          *notifyconfig.Policy          `json:"policy,omitempty"`
	Channels        []notifyconfig.ChannelSetting `json:"channels"`
	Profiles        []notifyconfig.Profile        `json:"profiles"`
	ProviderCatalog []notifyconfig.CatalogEntry   `json:"provider_catalog"`
}

// Tenant-scoped writes are authorised by nexxauth (an admin, or the tenant when
// its policy allows); this service only enforces the policy itself.

func (s *Server) handleGetAdminConfig(w http.ResponseWriter, r *http.Request) {
	scope, ok := s.scopeFrom(w, r.URL.Query().Get("scope"), r.URL.Query().Get("tenant_id"))
	if !ok {
		return
	}
	channels, err := s.config.ChannelSettings(r.Context(), scope)
	if err != nil {
		s.serverError(w, "list channel settings", err)
		return
	}
	profiles, err := s.config.Profiles(r.Context(), scope)
	if err != nil {
		s.serverError(w, "list profiles", err)
		return
	}
	resp := configSnapshot{Scope: scope.Name(), Channels: channels, Profiles: profiles, ProviderCatalog: notifyconfig.Catalog()}
	if scope.TenantID != "" {
		policy, err := s.config.Policy(r.Context(), scope.TenantID)
		if err != nil {
			s.serverError(w, "get tenant policy", err)
			return
		}
		resp.TenantID, resp.Policy = &scope.TenantID, &policy
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePutChannelSetting(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Scope    string  `json:"scope"`
		TenantID *string `json:"tenant_id"`
		Enabled  bool    `json:"enabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	scope, ok := s.scopeFrom(w, req.Scope, valueOr(req.TenantID, ""))
	if !ok {
		return
	}
	channel := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "channel")))
	if err := s.config.SetChannel(r.Context(), scope, channel, req.Enabled); err != nil {
		s.configError(w, "save channel setting", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUpsertProfile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID        string            `json:"id"`
		Scope     string            `json:"scope"`
		TenantID  *string           `json:"tenant_id"`
		Channel   string            `json:"channel"`
		Provider  string            `json:"provider"`
		Name      string            `json:"name"`
		Config    map[string]string `json:"config"`
		Enabled   bool              `json:"enabled"`
		IsDefault bool              `json:"is_default"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	scope, ok := s.scopeFrom(w, req.Scope, valueOr(req.TenantID, ""))
	if !ok || !s.tenantMayManage(w, r, scope) {
		return
	}
	id, err := s.config.SaveProfile(r.Context(), notifyconfig.ProfileInput{
		ID: req.ID, Scope: scope, Channel: req.Channel, Provider: req.Provider, Name: req.Name,
		Config: req.Config, Enabled: req.Enabled, IsDefault: req.IsDefault,
	})
	if err != nil {
		s.configError(w, "save profile", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	scope, ok := s.scopeFrom(w, r.URL.Query().Get("scope"), r.URL.Query().Get("tenant_id"))
	if !ok || !s.tenantMayManage(w, r, scope) {
		return
	}
	if err := s.config.DeleteProfile(r.Context(), chi.URLParam(r, "id"), scope); err != nil {
		s.configError(w, "delete profile", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetTenantPolicy(w http.ResponseWriter, r *http.Request) {
	policy, err := s.config.Policy(r.Context(), chi.URLParam(r, "tenantId"))
	if err != nil {
		s.serverError(w, "get tenant policy", err)
		return
	}
	writeJSON(w, http.StatusOK, policy)
}

func (s *Server) handlePutTenantPolicy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AllowTenantEnvs bool `json:"allow_tenant_envs"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	policy := notifyconfig.Policy{TenantID: chi.URLParam(r, "tenantId"), AllowTenantEnvs: req.AllowTenantEnvs}
	if err := s.config.SetPolicy(r.Context(), policy); err != nil {
		s.serverError(w, "save tenant policy", err)
		return
	}
	writeJSON(w, http.StatusOK, policy)
}

func (s *Server) scopeFrom(w http.ResponseWriter, scope, tenantID string) (notifyconfig.Scope, bool) {
	parsed, err := notifyconfig.ParseScope(scope, tenantID)
	if err != nil {
		errJSON(w, http.StatusBadRequest, "tenant_id is required for tenant scope")
		return notifyconfig.Scope{}, false
	}
	return parsed, true
}

// tenantMayManage answers 403 unless the scope is global or the tenant's
// policy lets it keep its own credentials.
func (s *Server) tenantMayManage(w http.ResponseWriter, r *http.Request, scope notifyconfig.Scope) bool {
	if scope.TenantID == "" {
		return true
	}
	policy, err := s.config.Policy(r.Context(), scope.TenantID)
	if err != nil {
		s.serverError(w, "get tenant policy", err)
		return false
	}
	if !policy.AllowTenantEnvs {
		errJSON(w, http.StatusForbidden, "tenant is not allowed to manage notify envs")
		return false
	}
	return true
}

func (s *Server) configError(w http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, notifyconfig.ErrInvalid):
		errJSON(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), notifyconfig.ErrInvalid.Error()+": "))
	case errors.Is(err, notifyconfig.ErrNotFound):
		errJSON(w, http.StatusNotFound, "profile not found")
	default:
		s.serverError(w, what, err)
	}
}
