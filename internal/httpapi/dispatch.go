package httpapi

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/nexxserve/nexxnotify/internal/config"
	"github.com/nexxserve/nexxnotify/internal/flow"
	"github.com/nexxserve/nexxnotify/internal/notifyconfig"
	"github.com/nexxserve/nexxnotify/internal/provider"
	"github.com/nexxserve/nexxnotify/internal/sends"
)

// delivery is one message to one address on one channel.
type delivery struct {
	tenantID string
	receiver string
	channel  string
	to       string
	content  *flow.MessageContent
}

func deliveryFor(tenantID string, del flow.ResolvedDelivery) delivery {
	content := del.Payload.Content
	if content == nil {
		content = &flow.MessageContent{}
	}
	return delivery{
		tenantID: tenantID, receiver: del.Receiver.Name, channel: del.Payload.Channel,
		to: addressFor(del.Payload.Channel, del.Receiver), content: content,
	}
}

func addressFor(channel string, r flow.Receiver) string {
	switch channel {
	case "email":
		return r.Email
	case "sms", "whatsapp":
		return r.Phone
	case "fcm", "push":
		return r.FCMToken
	}
	return ""
}

// deliver sends d through the tenant's provider profile, else the global one,
// else the environment's providers, and says what happened.
func (s *Server) deliver(ctx context.Context, d delivery) sends.Result {
	res := sends.Result{Receiver: d.receiver, Channel: d.channel}
	enabled, err := s.config.ChannelEnabled(ctx, d.channel, d.tenantID)
	if err != nil {
		s.log.Error("check channel", "channel", d.channel, "tenant_id", d.tenantID, "error", err)
		return failed(res, provider.Undeliverable, "internal error")
	}
	if !enabled {
		return skipped(res, "channel disabled")
	}
	if d.to == "" {
		return skipped(res, fmt.Sprintf("no %s address for receiver", d.channel))
	}
	prof, err := s.config.Resolve(ctx, d.channel, d.tenantID)
	if err != nil {
		s.log.Error("resolve provider profile", "channel", d.channel, "tenant_id", d.tenantID, "error", err)
		return failed(res, provider.Undeliverable, "internal error")
	}
	if prof == nil {
		if _, ok := s.registry.Default(provider.Channel(apiChannel(d.channel))); !ok {
			return skipped(res, "channel disabled: no provider configured")
		}
	}
	sent, err := s.send(ctx, prof, d)
	if err != nil {
		code, reason := provider.Classify(err)
		s.log.Warn("dispatch failed", "channel", d.channel, "tenant_id", d.tenantID, "error_code", code, "error", err)
		return failed(res, code, reason)
	}
	res.Status, res.Provider, res.MessageID = sends.Sent, sent.Provider, sent.Message
	if prof != nil {
		res.ProfileID = &prof.ID
	}
	s.log.Info("dispatch success", "channel", d.channel, "tenant_id", d.tenantID, "provider", sent.Provider)
	return res
}

func failed(res sends.Result, code provider.ErrorCode, reason string) sends.Result {
	res.Status, res.ErrorCode, res.Error = sends.Failed, code, reason
	return res
}

func skipped(res sends.Result, reason string) sends.Result {
	res.Status, res.Error = sends.Skipped, reason
	return res
}

func (s *Server) send(ctx context.Context, prof *notifyconfig.Resolved, d delivery) (provider.SendResult, error) {
	if prof == nil {
		return s.sendWithRegistry(ctx, d)
	}
	res, err := s.sendWithProfile(ctx, prof, d)
	res.Provider = prof.Provider
	return res, err
}

func (s *Server) sendWithRegistry(ctx context.Context, d delivery) (provider.SendResult, error) {
	c := d.content
	switch d.channel {
	case "email":
		return s.registry.DispatchEmail(ctx, d.to, c.Subject, htmlOrText(c), c.Body)
	case "sms":
		return s.registry.DispatchSMS(ctx, d.to, c.Body)
	case "whatsapp":
		return s.registry.DispatchWhatsApp(ctx, d.to, c.Body)
	case "fcm", "push":
		return s.registry.DispatchPush(ctx, d.to, c.Title, c.Body, stringData(c.Data))
	}
	return provider.SendResult{}, fmt.Errorf("unsupported channel: %s", d.channel)
}

func (s *Server) sendWithProfile(ctx context.Context, prof *notifyconfig.Resolved, d delivery) (provider.SendResult, error) {
	cfg, c := prof.Config, d.content
	email := provider.EmailMessage{To: d.to, Subject: c.Subject, HTMLBody: htmlOrText(c), TextBody: c.Body}
	switch {
	case prof.Provider == "smtp" && d.channel == "email":
		port, err := smtpPort(cfg["port"])
		if err != nil {
			return provider.SendResult{}, err
		}
		smtp := provider.NewSMTP(config.SMTPConfig{Host: cfg["host"], Port: port, Username: cfg["username"],
			Password: cfg["password"], From: firstNonEmpty(cfg["from"], cfg["username"])})
		return smtp.SendEmail(ctx, email)
	case prof.Provider == "resend" && d.channel == "email":
		return provider.NewResend(config.ResendConfig{APIKey: cfg["api_key"], From: cfg["from"]}).SendEmail(ctx, email)
	case prof.Provider == "twilio" && (d.channel == "sms" || d.channel == "whatsapp"):
		twilio := provider.NewTwilio(config.TwilioConfig{AccountSID: cfg["account_sid"], AuthToken: cfg["auth_token"],
			SMSFrom: cfg["sms_from"], WhatsAppFrom: cfg["whatsapp_from"], StatusCallbackURL: s.twilio.statusURL})
		if d.channel == "whatsapp" {
			return twilio.SendWhatsApp(ctx, provider.SMSMessage{To: d.to, Body: c.Body})
		}
		return twilio.SendSMS(ctx, provider.SMSMessage{To: d.to, Body: c.Body})
	case prof.Provider == "fcm" && (d.channel == "push" || d.channel == "fcm"):
		fcm := provider.NewFCM(config.FCMConfig{ProjectID: cfg["project_id"], ClientEmail: cfg["client_email"], Credentials: cfg["credentials_json"]})
		return fcm.SendPush(ctx, provider.PushMessage{Token: d.to, Title: c.Title, Body: c.Body, Data: stringData(c.Data)})
	}
	return provider.SendResult{}, fmt.Errorf("provider %s cannot send %s", prof.Provider, d.channel)
}

func smtpPort(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 587, nil
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port <= 0 || port > 65535 {
		return 0, fmt.Errorf("smtp profile: port %q is not valid", raw)
	}
	return port, nil
}

func htmlOrText(c *flow.MessageContent) string {
	if c.HTML != "" {
		return c.HTML
	}
	return c.Body
}

func stringData(data map[string]any) map[string]string {
	out := make(map[string]string, len(data))
	for k, v := range data {
		out[k] = fmt.Sprintf("%v", v)
	}
	return out
}

// apiChannel names a delivery channel as settings and providers do (fcm is push).
func apiChannel(channel string) string {
	if channel == "fcm" {
		return "push"
	}
	return channel
}
