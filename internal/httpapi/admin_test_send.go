package httpapi

import (
	"context"
	"html"
	"net/http"
	"strings"

	"github.com/nexxserve/nexxnotify/internal/flow"
	"github.com/nexxserve/nexxnotify/internal/notifyconfig"
	"github.com/nexxserve/nexxnotify/internal/provider"
	"github.com/nexxserve/nexxnotify/internal/sends"
)

type testSendResult struct {
	sendDeliveryResult
	Provider string `json:"provider,omitempty"`
	// Detail is the provider's own error, for the admin checking credentials;
	// stored credential values are masked out of it.
	Detail string `json:"detail,omitempty"`
}

// handleTestSend sends one message straight to an address so an admin can
// check credentials. With profile_id it goes through that stored profile,
// enabled or not; without, through the provider a real send would pick. Either
// way the channel switch is ignored: a provider is tested before the channel
// is turned on.
func (s *Server) handleTestSend(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TenantID  string `json:"tenant_id"`
		ProfileID string `json:"profile_id"`
		Channel   string `json:"channel"`
		To        string `json:"to"`
		Subject   string `json:"subject"`
		Body      string `json:"body"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.TenantID, req.ProfileID = strings.TrimSpace(req.TenantID), strings.TrimSpace(req.ProfileID)
	req.Channel, req.To = apiChannel(strings.ToLower(strings.TrimSpace(req.Channel))), strings.TrimSpace(req.To)
	if req.To == "" || (req.Channel == "" && req.ProfileID == "") {
		errJSON(w, http.StatusBadRequest, "to, and channel or profile_id, are required")
		return
	}

	var prof *notifyconfig.Resolved
	if req.ProfileID != "" {
		scope := notifyconfig.Scope{TenantID: req.TenantID}
		found, channel, err := s.config.ProfileForTest(r.Context(), req.ProfileID, scope)
		if err != nil {
			s.configError(w, "load profile for test", err)
			return
		}
		if req.Channel != "" && req.Channel != channel {
			errJSON(w, http.StatusBadRequest, "profile sends "+channel+", not "+req.Channel)
			return
		}
		prof, req.Channel = found, channel
	} else {
		ready, err := s.providerReady(r.Context(), req.Channel, req.TenantID)
		if err != nil {
			s.serverError(w, "check channel provider", err)
			return
		}
		if !ready {
			errJSON(w, http.StatusConflict, "no "+req.Channel+" provider is configured")
			return
		}
		if prof, err = s.config.Resolve(r.Context(), req.Channel, req.TenantID); err != nil {
			s.serverError(w, "resolve provider profile", err)
			return
		}
	}

	writeJSON(w, http.StatusOK, s.testDeliver(r.Context(), prof, req.Channel, req.To,
		firstNonEmpty(req.Subject, "Nexxnotify test"), firstNonEmpty(req.Body, "Nexxnotify test message")))
}

// testDeliver sends a test message through prof, or the environment's
// providers when prof is nil, and says what happened.
func (s *Server) testDeliver(ctx context.Context, prof *notifyconfig.Resolved, channel, to, subject, body string) testSendResult {
	d := delivery{
		receiver: to, channel: channel, to: to,
		content: &flow.MessageContent{Subject: subject, Body: body, HTML: "<p>" + html.EscapeString(body) + "</p>", Title: subject, Data: map[string]any{"test": "1"}},
	}
	out := testSendResult{sendDeliveryResult: sendDeliveryResult{Receiver: to, Channel: channel}}
	sent, err := s.send(ctx, prof, d)
	if err != nil {
		code, reason := provider.Classify(err)
		s.log.Warn("test send failed", "channel", channel, "provider", sent.Provider, "error_code", code, "error", err)
		out.Status, out.ErrorCode, out.Error, out.Provider = string(sends.Failed), string(code), reason, sent.Provider
		if detail := testErrorDetail(err, prof); detail != reason {
			out.Detail = detail
		}
		return out
	}
	out.Status, out.Provider = string(sends.Sent), sent.Provider
	return out
}

// testErrorDetail is err's text, cut to a readable length, with prof's secret
// values masked so a provider echoing one back leaks nothing.
func testErrorDetail(err error, prof *notifyconfig.Resolved) string {
	detail := err.Error()
	if prof != nil {
		for k, v := range prof.Config {
			if notifyconfig.IsSecretKey(k) && len(v) >= 4 {
				detail = strings.ReplaceAll(detail, v, "****")
			}
		}
	}
	if len(detail) > 300 {
		detail = strings.ToValidUTF8(detail[:300], "") + "…"
	}
	return detail
}
