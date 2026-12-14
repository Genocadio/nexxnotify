package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/nexxserve/nexxnotify/internal/flow"
	"github.com/nexxserve/nexxnotify/internal/provider"
	"github.com/nexxserve/nexxnotify/internal/config"
)

type resolvedProfile struct {
	Provider string
	Config   map[string]string
}

func (s *Server) resolveProfile(ctx context.Context, channel string, tenantID string) (*resolvedProfile, error) {
	// tenant default if allowed/exists
	if strings.TrimSpace(tenantID) != "" {
		// check tenant policy allows tenant envs? selection should still honor tenant default if tenant configured and allowed; if tenant has profiles but not allowed, admin manages them so they still count as tenant-level (managed by admin). Requirement: "admin allow tenant to set his envs or restrict them" - restriction is about who can set, not whether tenant profiles apply.
		row := s.pool.QueryRow(ctx, `
SELECT provider, config FROM notify_provider_profiles
WHERE scope='tenant' AND tenant_id=$1 AND channel=$2 AND enabled=true
ORDER BY is_default DESC, updated_at DESC LIMIT 1`, tenantID, channel)
		var prov string
		var raw []byte
		err := row.Scan(&prov, &raw)
		if err == nil {
			cfg := map[string]string{}
			_ = json.Unmarshal(raw, &cfg)
			return &resolvedProfile{Provider: prov, Config: cfg}, nil
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}

	// global default
	row := s.pool.QueryRow(ctx, `
SELECT provider, config FROM notify_provider_profiles
WHERE scope='global' AND channel=$1 AND enabled=true
ORDER BY is_default DESC, updated_at DESC LIMIT 1`, channel)
	var prov string
	var raw []byte
	err := row.Scan(&prov, &raw)
	if err == nil {
		cfg := map[string]string{}
		_ = json.Unmarshal(raw, &cfg)
		return &resolvedProfile{Provider: prov, Config: cfg}, nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	return nil, nil
}

func (s *Server) channelEnabled(ctx context.Context, channel string, tenantID string) (bool, error) {
	// tenant override if exists
	if strings.TrimSpace(tenantID) != "" {
		var enabled bool
		err := s.pool.QueryRow(ctx, `SELECT enabled FROM notify_channel_settings WHERE scope='tenant' AND tenant_id=$1 AND channel=$2`, tenantID, channel).Scan(&enabled)
		if err == nil { return enabled, nil }
		if err != nil && !errors.Is(err, pgx.ErrNoRows) { return false, err }
	}
	var enabled bool
	err := s.pool.QueryRow(ctx, `SELECT enabled FROM notify_channel_settings WHERE scope='global' AND tenant_id IS NULL AND channel=$1`, channel).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return channel == "email", nil
	}
	if err != nil { return false, err }
	return enabled, nil
}

func (s *Server) dispatchResolved(ctx context.Context, tenantID string, del flow.ResolvedDelivery) sendDeliveryResult {
	ch := del.Payload.Channel
	content := del.Payload.Content
	if content == nil { content = &flow.MessageContent{} }
	result := sendDeliveryResult{Receiver: del.Receiver.Name, Channel: ch}

	enabled, err := s.channelEnabled(ctx, ch, tenantID)
	if err != nil { result.Status="failed"; result.Error=err.Error(); return result }
	if !enabled { result.Status="skipped"; result.Error="channel disabled"; return result }

	to := ""
	switch ch {
	case "email":
		to = del.Receiver.Email
	case "sms", "whatsapp":
		to = del.Receiver.Phone
	case "fcm", "push":
		to = del.Receiver.FCMToken
	}
	if to == "" { result.Status="skipped"; result.Error=fmt.Sprintf("no %s address for receiver", ch); return result }

	prof, err := s.resolveProfile(ctx, ch, tenantID)
	if err != nil { result.Status="failed"; result.Error=err.Error(); return result }

	var sendErr error
	if prof != nil {
		sendErr = s.dispatchWithProfile(ctx, prof, ch, to, content)
	} else {
		// fallback to env/static registry
		sendErr = s.dispatchWithRegistry(ctx, ch, to, content)
	}

	if sendErr != nil {
		result.Status = "failed"
		result.Error = sendErr.Error()
		s.log.Error("dispatch failed", "channel", ch, "receiver", to, "tenant_id", tenantID, "error", sendErr)
	} else {
		result.Status = "sent"
		s.log.Info("dispatch success", "channel", ch, "receiver", to, "tenant_id", tenantID, "provider", func() string { if prof!=nil { return prof.Provider }; return "env" }())
	}
	return result
}

func (s *Server) dispatchWithRegistry(ctx context.Context, ch, to string, content *flow.MessageContent) error {
	switch ch {
	case "email":
		htmlBody := content.HTML
		textBody := content.Body
		if htmlBody == "" { htmlBody = textBody }
		_, err := s.registry.DispatchEmail(ctx, to, content.Subject, htmlBody, textBody)
		return err
	case "sms":
		_, err := s.registry.DispatchSMS(ctx, to, content.Body)
		return err
	case "whatsapp":
		_, err := s.registry.DispatchWhatsApp(ctx, to, content.Body)
		return err
	case "fcm", "push":
		data := map[string]string{}
		for k,v := range content.Data { data[k]=fmt.Sprintf("%v", v) }
		_, err := s.registry.DispatchPush(ctx, to, content.Title, content.Body, data)
		return err
	default:
		return fmt.Errorf("unsupported channel: %s", ch)
	}
}

func (s *Server) dispatchWithProfile(ctx context.Context, prof *resolvedProfile, ch, to string, content *flow.MessageContent) error {
	cfg := prof.Config
	switch prof.Provider {
	case "smtp":
		p := provider.NewSMTP(config.SMTPConfig{Host:cfg["host"], Port: atoi(cfg["port"],587), Username:cfg["username"], Password:cfg["password"], From:first(cfg["from"], cfg["username"])})
		if ch != "email" { return fmt.Errorf("smtp supports email only") }
		htmlBody := content.HTML; textBody := content.Body; if htmlBody=="" { htmlBody=textBody }
		_, err := p.SendEmail(ctx, provider.EmailMessage{To:to, Subject:content.Subject, HTMLBody:htmlBody, TextBody:textBody})
		return err
	case "resend":
		// Resend send runtime is not implemented in this codebase version; keep explicit error.
		return fmt.Errorf("provider resend is configured but send runtime is not implemented; use smtp or env-configured provider")
	case "ses":
		return fmt.Errorf("provider ses is configured but send runtime is not implemented; use smtp or env-configured provider")
	case "twilio":
		p := provider.NewTwilio(config.TwilioConfig{AccountSID:cfg["account_sid"], AuthToken:cfg["auth_token"], SMSFrom:cfg["sms_from"], WhatsAppFrom:cfg["whatsapp_from"], SendGridAPIKey:cfg["sendgrid_api_key"], SendGridFrom:cfg["sendgrid_from"]})
		switch ch {
		case "sms":
			_, err := p.SendSMS(ctx, provider.SMSMessage{From:cfg["sms_from"], To:to, Body:content.Body}); return err
		case "whatsapp":
			_, err := p.SendWhatsApp(ctx, provider.SMSMessage{From:cfg["whatsapp_from"], To:to, Body:content.Body}); return err
		case "email":
			return fmt.Errorf("twilio email send is not implemented in runtime; configure smtp/resend env sender")
		default:
			return fmt.Errorf("twilio does not support channel %s", ch)
		}
	case "infobip":
		return fmt.Errorf("provider infobip is configured but send runtime is not implemented; use twilio/smtp or env-configured provider")
	case "fcm":
		if ch != "push" && ch != "fcm" { return fmt.Errorf("fcm supports push only") }
		p := provider.NewFCM(config.FCMConfig{ProjectID:cfg["project_id"], ClientEmail:cfg["client_email"], Credentials:cfg["credentials_json"]})
		data := map[string]string{}
		for k,v := range content.Data { data[k]=fmt.Sprintf("%v", v) }
		_, err := p.SendPush(ctx, provider.PushMessage{Token:to, Title:content.Title, Body:content.Body, Data:data}); return err
	default:
		return fmt.Errorf("unsupported provider: %s", prof.Provider)
	}
}

func atoi(s string, def int) int { var n int; _, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n); if err!=nil||n==0 { return def }; return n }
func first(v ...string) string { for _,x:=range v { if strings.TrimSpace(x)!="" { return x } }; return "" }
