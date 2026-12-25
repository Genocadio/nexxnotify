package httpapi

import (
	"html"
	"net/http"
	"strings"

	"github.com/nexxserve/nexxnotify/internal/flow"
	"github.com/nexxserve/nexxnotify/internal/sends"
)

// handleTestSend sends one message straight to an address, through the same
// provider choice a real send would use, so an admin can check credentials.
func (s *Server) handleTestSend(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TenantID string `json:"tenant_id"`
		Channel  string `json:"channel"`
		To       string `json:"to"`
		Subject  string `json:"subject"`
		Body     string `json:"body"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Channel, req.To = strings.ToLower(strings.TrimSpace(req.Channel)), strings.TrimSpace(req.To)
	if req.Channel == "" || req.To == "" {
		errJSON(w, http.StatusBadRequest, "channel and to are required")
		return
	}
	body := firstNonEmpty(req.Body, "Nexxnotify test message")
	subject := firstNonEmpty(req.Subject, "Nexxnotify test")
	res := s.deliver(r.Context(), delivery{
		tenantID: strings.TrimSpace(req.TenantID), receiver: req.To, channel: req.Channel, to: req.To,
		content: &flow.MessageContent{Subject: subject, Body: body, HTML: "<p>" + html.EscapeString(body) + "</p>", Title: subject, Data: map[string]any{"test": "1"}},
	})
	if res.Status == sends.Skipped && res.Error == "channel disabled" {
		errJSON(w, http.StatusBadRequest, "channel disabled")
		return
	}
	writeJSON(w, http.StatusOK, sendDeliveryResult{
		Receiver: res.Receiver, Channel: res.Channel, Status: string(res.Status), ErrorCode: string(res.ErrorCode), Error: res.Error,
	})
}
