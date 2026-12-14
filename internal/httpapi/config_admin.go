package httpapi

import (
	"github.com/nexxserve/nexxnotify/internal/flow"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type providerProfile struct {
	ID        string            `json:"id"`
	Scope     string            `json:"scope"`
	TenantID  *string           `json:"tenant_id,omitempty"`
	Channel   string            `json:"channel"`
	Provider  string            `json:"provider"`
	Name      string            `json:"name"`
	Config    map[string]string `json:"config"`
	Enabled   bool              `json:"enabled"`
	IsDefault bool              `json:"is_default"`
}

type channelSetting struct {
	Channel string `json:"channel"`
	Enabled bool   `json:"enabled"`
}

type tenantPolicy struct {
	TenantID        string `json:"tenant_id"`
	AllowTenantEnvs bool   `json:"allow_tenant_envs"`
}

type configSnapshot struct {
	Scope          string            `json:"scope"`
	TenantID       *string           `json:"tenant_id,omitempty"`
	Policy         *tenantPolicy     `json:"policy,omitempty"`
	Channels       []channelSetting  `json:"channels"`
	Profiles       []providerProfile `json:"profiles"`
	ProviderCatalog []providerCatalog `json:"provider_catalog"`
}

type providerCatalog struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Channels []string `json:"channels"`
	Fields   []string `json:"fields"`
}

func providerCatalogFor(id string) providerCatalog {
	switch id {
	case "smtp":
		return providerCatalog{ID:"smtp", Name:"SMTP", Channels:[]string{"email"}, Fields:[]string{"host","port","username","password","from"}}
	case "resend":
		return providerCatalog{ID:"resend", Name:"Resend", Channels:[]string{"email"}, Fields:[]string{"api_key","from"}}
	case "ses":
		return providerCatalog{ID:"ses", Name:"Amazon SES", Channels:[]string{"email"}, Fields:[]string{"region","access_key_id","secret_access_key","from"}}
	case "twilio":
		return providerCatalog{ID:"twilio", Name:"Twilio", Channels:[]string{"email","sms","whatsapp"}, Fields:[]string{"account_sid","auth_token","sms_from","whatsapp_from","sendgrid_api_key","sendgrid_from"}}
	case "infobip":
		return providerCatalog{ID:"infobip", Name:"Infobip", Channels:[]string{"sms","whatsapp"}, Fields:[]string{"api_key","base_url","sms_from","whatsapp_from"}}
	case "fcm":
		return providerCatalog{ID:"fcm", Name:"FCM", Channels:[]string{"push"}, Fields:[]string{"project_id","client_email","credentials_json"}}
	default:
		return providerCatalog{ID:id, Name:id, Channels:[]string{}, Fields:[]string{}}
	}
}

func (s *Server) providerCatalog() []providerCatalog {
	ids := []string{"smtp","resend","ses","twilio","infobip","fcm"}
	out := make([]providerCatalog, 0, len(ids))
	for _, id := range ids { out = append(out, providerCatalogFor(id)) }
	return out
}

func normalizeScope(scope string) string {
	scope = strings.TrimSpace(strings.ToLower(scope))
	if scope == "tenant" { return "tenant" }
	return "global"
}

func (s *Server) getTenantPolicy(ctx context.Context, tenantID string) (tenantPolicy, error) {
	var p tenantPolicy
	p.TenantID = tenantID
	err := s.pool.QueryRow(ctx, `SELECT tenant_id, allow_tenant_envs FROM notify_tenant_policies WHERE tenant_id=$1`, tenantID).Scan(&p.TenantID, &p.AllowTenantEnvs)
	if errors.Is(err, pgx.ErrNoRows) {
		return tenantPolicy{TenantID: tenantID, AllowTenantEnvs: false}, nil
	}
	return p, err
}

func (s *Server) upsertTenantPolicy(ctx context.Context, tenantID string, allow bool) (tenantPolicy, error) {
	_, err := s.pool.Exec(ctx, `
INSERT INTO notify_tenant_policies (tenant_id, allow_tenant_envs, updated_at)
VALUES ($1,$2,now())
ON CONFLICT (tenant_id) DO UPDATE SET allow_tenant_envs=EXCLUDED.allow_tenant_envs, updated_at=now()`, tenantID, allow)
	if err != nil { return tenantPolicy{}, err }
	return tenantPolicy{TenantID: tenantID, AllowTenantEnvs: allow}, nil
}

func (s *Server) listChannelSettingsScope(ctx context.Context, scope string, tenantID *string) ([]channelSetting, error) {
	rows, err := s.pool.Query(ctx, `SELECT channel, enabled FROM notify_channel_settings WHERE scope=$1 AND (($2::text IS NULL AND tenant_id IS NULL) OR tenant_id=$2) ORDER BY channel`, scope, tenantID)
	if err != nil { return nil, err }
	defer rows.Close()
	out := []channelSetting{}
	seen := map[string]bool{}
	for rows.Next() {
		var c channelSetting
		if err := rows.Scan(&c.Channel, &c.Enabled); err != nil { return nil, err }
		out = append(out, c); seen[c.Channel]=true
	}
	for _, ch := range []string{"email","sms","whatsapp","push"} {
		if !seen[ch] { out = append(out, channelSetting{Channel: ch, Enabled: ch=="email" && scope=="global"}) }
	}
	return out, rows.Err()
}

func (s *Server) upsertChannelSettingScope(ctx context.Context, scope string, tenantID *string, channel string, enabled bool) error {
	_, err := s.pool.Exec(ctx, `
INSERT INTO notify_channel_settings (scope, tenant_id, channel, enabled, updated_at)
VALUES ($1,$2,$3,$4,now())
ON CONFLICT (scope, tenant_id, channel) DO UPDATE SET enabled=EXCLUDED.enabled, updated_at=now()`, scope, tenantID, channel, enabled)
	return err
}

func (s *Server) listProfiles(ctx context.Context, scope string, tenantID *string) ([]providerProfile, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id::text, scope, tenant_id, channel, provider, name, config, enabled, is_default
FROM notify_provider_profiles
WHERE scope=$1 AND (($2::text IS NULL AND tenant_id IS NULL) OR tenant_id=$2)
ORDER BY channel, is_default DESC, updated_at DESC`, scope, tenantID)
	if err != nil { return nil, err }
	defer rows.Close()
	out := []providerProfile{}
	for rows.Next() {
		var p providerProfile
		var raw []byte
		if err := rows.Scan(&p.ID, &p.Scope, &p.TenantID, &p.Channel, &p.Provider, &p.Name, &raw, &p.Enabled, &p.IsDefault); err != nil { return nil, err }
		cfg := map[string]string{}
		if len(raw) > 0 { _ = json.Unmarshal(raw, &cfg) }
		p.Config = maskConfig(cfg)
		out = append(out, p)
	}
	return out, rows.Err()
}

func maskConfig(cfg map[string]string) map[string]string {
	out := map[string]string{}
	for k,v := range cfg {
		lk := strings.ToLower(k)
		if v == "" { out[k] = ""; continue }
		if strings.Contains(lk,"secret") || strings.Contains(lk,"password") || strings.Contains(lk,"token") || strings.Contains(lk,"api_key") || strings.Contains(lk,"key") || strings.Contains(lk,"credentials") {
			if len(v) <= 6 { out[k] = "****" } else { out[k] = v[:2] + "****" + v[len(v)-2:] }
		} else {
			out[k] = v
		}
	}
	return out
}

func (s *Server) handleGetAdminConfig(w http.ResponseWriter, r *http.Request) {
	scope := normalizeScope(r.URL.Query().Get("scope"))
	var tenantID *string
	if t := strings.TrimSpace(r.URL.Query().Get("tenant_id")); t != "" { tenantID = &t }
	if scope == "tenant" && tenantID == nil { errJSON(w, http.StatusBadRequest, "tenant_id is required for tenant scope"); return }
	channels, err := s.listChannelSettingsScope(r.Context(), scope, tenantID)
	if err != nil { s.log.Error("list channel settings", "error", err); errJSON(w, 500, "internal error"); return }
	profiles, err := s.listProfiles(r.Context(), scope, tenantID)
	if err != nil { s.log.Error("list profiles", "error", err); errJSON(w, 500, "internal error"); return }
	resp := configSnapshot{Scope: scope, TenantID: tenantID, Channels: channels, Profiles: profiles, ProviderCatalog: s.providerCatalog()}
	if tenantID != nil {
		pol, err := s.getTenantPolicy(r.Context(), *tenantID)
		if err != nil { s.log.Error("get tenant policy", "error", err); errJSON(w, 500, "internal error"); return }
		resp.Policy = &pol
	}
	writeJSON(w, 200, resp)
}

func (s *Server) handlePutChannelSetting(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Scope    string  `json:"scope"`
		TenantID *string `json:"tenant_id"`
		Enabled  bool    `json:"enabled"`
	}
	if !decodeJSON(w, r, &req) { return }
	scope := normalizeScope(req.Scope)
	channel := strings.TrimSpace(strings.ToLower(chi.URLParam(r, "channel")))
	if channel == "" { errJSON(w, 400, "channel is required"); return }
	if scope == "tenant" && (req.TenantID == nil || strings.TrimSpace(*req.TenantID) == "") { errJSON(w, 400, "tenant_id is required"); return }
	// tenant-scope writes are authorized by Nexxauth (admin or tenant if allowed by policy).
	if err := s.upsertChannelSettingScope(r.Context(), scope, req.TenantID, channel, req.Enabled); err != nil { s.log.Error("upsert channel setting", "error", err); errJSON(w, 500, "internal error"); return }
	writeJSON(w, 200, map[string]any{"ok":true})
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
	if !decodeJSON(w, r, &req) { return }
	scope := normalizeScope(req.Scope)
	if scope == "tenant" && (req.TenantID == nil || strings.TrimSpace(*req.TenantID) == "") { errJSON(w, 400, "tenant_id is required"); return }
	if scope == "tenant" {
		pol, err := s.getTenantPolicy(r.Context(), *req.TenantID)
		if err != nil { errJSON(w, 500, "internal error"); return }
		if !pol.AllowTenantEnvs { errJSON(w, 403, "tenant is not allowed to manage notify envs"); return }
	}
	req.Channel = strings.TrimSpace(strings.ToLower(req.Channel))
	req.Provider = strings.TrimSpace(strings.ToLower(req.Provider))
	req.Name = strings.TrimSpace(req.Name)
	if req.Channel == "" || req.Provider == "" || req.Name == "" { errJSON(w, 400, "channel, provider and name are required"); return }
	if req.Config == nil { req.Config = map[string]string{} }
	id := strings.TrimSpace(req.ID)
	if id == "" { id = uuid.NewString() }
	// when setting default, clear other defaults in same scope/channel
	tx, err := s.pool.Begin(r.Context())
	if err != nil { errJSON(w, 500, "internal error"); return }
	defer tx.Rollback(r.Context())
	if req.IsDefault {
		if scope == "global" {
			_, err = tx.Exec(r.Context(), `UPDATE notify_provider_profiles SET is_default=false WHERE scope='global' AND channel=$1`, req.Channel)
		} else {
			_, err = tx.Exec(r.Context(), `UPDATE notify_provider_profiles SET is_default=false WHERE scope='tenant' AND tenant_id=$1 AND channel=$2`, *req.TenantID, req.Channel)
		}
		if err != nil { errJSON(w, 500, "internal error"); return }
	}
	// preserve existing secrets when client sends masked/empty values
	finalCfg := map[string]string{}
	for k,v := range req.Config { finalCfg[k]=v }
	var existingRaw []byte
	_ = tx.QueryRow(r.Context(), `SELECT config FROM notify_provider_profiles WHERE id=$1::uuid`, id).Scan(&existingRaw)
	if len(existingRaw) > 0 {
		existing := map[string]string{}
		_ = json.Unmarshal(existingRaw, &existing)
		for k, v := range finalCfg {
			if v == "" || strings.Contains(v, "****") {
				if ev, ok := existing[k]; ok { finalCfg[k] = ev }
			}
		}
	}
	b, _ := json.Marshal(finalCfg)
	_, err = tx.Exec(r.Context(), `
INSERT INTO notify_provider_profiles (id, scope, tenant_id, channel, provider, name, config, enabled, is_default, updated_at)
VALUES ($1::uuid,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,now())
ON CONFLICT (id) DO UPDATE SET channel=EXCLUDED.channel, provider=EXCLUDED.provider, name=EXCLUDED.name, config=EXCLUDED.config, enabled=EXCLUDED.enabled, is_default=EXCLUDED.is_default, updated_at=now()`,
		id, scope, req.TenantID, req.Channel, req.Provider, req.Name, string(b), req.Enabled, req.IsDefault)
	if err != nil { s.log.Error("upsert profile", "error", err); errJSON(w, 500, "internal error"); return }
	if err := tx.Commit(r.Context()); err != nil { errJSON(w, 500, "internal error"); return }
	writeJSON(w, 200, map[string]any{"ok":true, "id":id})
}

func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	scope := normalizeScope(r.URL.Query().Get("scope"))
	tenantID := strings.TrimSpace(r.URL.Query().Get("tenant_id"))
	if scope == "tenant" {
		if tenantID == "" { errJSON(w,400,"tenant_id is required"); return }
		pol, err := s.getTenantPolicy(r.Context(), tenantID)
		if err != nil { errJSON(w,500,"internal error"); return }
		if !pol.AllowTenantEnvs { errJSON(w,403,"tenant is not allowed to manage notify envs"); return }
		_, err = s.pool.Exec(r.Context(), `DELETE FROM notify_provider_profiles WHERE id=$1::uuid AND scope='tenant' AND tenant_id=$2`, id, tenantID)
		if err != nil { errJSON(w,500,"internal error"); return }
	} else {
		_, err := s.pool.Exec(r.Context(), `DELETE FROM notify_provider_profiles WHERE id=$1::uuid AND scope='global'`, id)
		if err != nil { errJSON(w,500,"internal error"); return }
	}
	writeJSON(w, 200, map[string]any{"ok":true})
}

func (s *Server) handleGetTenantPolicy(w http.ResponseWriter, r *http.Request) {
	tenantID := chi.URLParam(r, "tenantId")
	pol, err := s.getTenantPolicy(r.Context(), tenantID)
	if err != nil { errJSON(w,500,"internal error"); return }
	writeJSON(w, 200, pol)
}

func (s *Server) handlePutTenantPolicy(w http.ResponseWriter, r *http.Request) {
	tenantID := chi.URLParam(r, "tenantId")
	var req struct { AllowTenantEnvs bool `json:"allow_tenant_envs"` }
	if !decodeJSON(w,r,&req) { return }
	pol, err := s.upsertTenantPolicy(r.Context(), tenantID, req.AllowTenantEnvs)
	if err != nil { errJSON(w,500,"internal error"); return }
	writeJSON(w, 200, pol)
}

func (s *Server) handleTestSend(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TenantID string `json:"tenant_id"`
		Channel  string `json:"channel"`
		To       string `json:"to"`
		Subject  string `json:"subject"`
		Body     string `json:"body"`
	}
	if !decodeJSON(w, r, &req) { return }
	req.Channel = strings.ToLower(strings.TrimSpace(req.Channel))
	req.To = strings.TrimSpace(req.To)
	if req.Channel == "" || req.To == "" { errJSON(w,400,"channel and to are required"); return }
	if req.Body == "" { req.Body = "Nexxnotify test message" }
	if req.Subject == "" { req.Subject = "Nexxnotify test" }
	content := &struct{Subject,Body,HTML,Title string; Data map[string]any}{
		Subject:req.Subject, Body:req.Body, HTML:"<p>"+req.Body+"</p>", Title:req.Subject, Data: map[string]any{},
	}
	// build a fake resolved delivery
	// Use flow-less direct dispatch by constructing ResolvedDelivery-like call
	// simpler: call dispatchWithProfile/registry directly
	dummy := struct{}{}; _ = dummy
	_ = content
	// direct path
	var delRes sendDeliveryResult
	// emulate
	ch := req.Channel
	to := req.To
	res := sendDeliveryResult{Receiver: to, Channel: ch}
	enabled, err := s.channelEnabled(r.Context(), ch, req.TenantID)
	if err != nil { errJSON(w,500,err.Error()); return }
	if !enabled { errJSON(w,400,"channel disabled"); return }
	prof, err := s.resolveProfile(r.Context(), ch, req.TenantID)
	if err != nil { errJSON(w,500,err.Error()); return }
	fc := &flow.MessageContent{Subject:req.Subject, Body:req.Body, HTML:"<p>"+req.Body+"</p>", Title:req.Subject, Data:map[string]any{"test":"1"}}
	var sendErr error
	if prof != nil { sendErr = s.dispatchWithProfile(r.Context(), prof, ch, to, fc) } else { sendErr = s.dispatchWithRegistry(r.Context(), ch, to, fc) }
	if sendErr != nil { res.Status="failed"; res.Error=sendErr.Error(); writeJSON(w,200,res); return }
	res.Status="sent"; delRes=res
	writeJSON(w,200,delRes)
}
