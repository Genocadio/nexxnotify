package httpapi

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/nexxserve/nexxnotify/internal/flow"
	"github.com/nexxserve/nexxnotify/internal/sends"
)

// maxSendIDLength bounds caller-chosen send ids.
const maxSendIDLength = 200

type sendReq struct {
	FlowID           string                          `json:"flow_id"`
	ID               string                          `json:"id"`
	TenantID         string                          `json:"tenant_id,omitempty"`
	Variables        map[string]any                  `json:"variables,omitempty"`
	Content          *flow.MessageContent            `json:"content,omitempty"`
	ChannelContent   map[string]*flow.MessageContent `json:"channel_content,omitempty"`
	ChannelVariables map[string]map[string]any       `json:"channel_variables,omitempty"`
	Receivers        []flow.Receiver                 `json:"receivers"`
}

type sendResponse struct {
	ID      string               `json:"id"`
	Status  string               `json:"status"`
	Results []sendDeliveryResult `json:"results"`
}

type sendDeliveryResult struct {
	Receiver  string `json:"receiver"`
	Channel   string `json:"channel"`
	Status    string `json:"status"`
	ErrorCode string `json:"error_code,omitempty"`
	Error     string `json:"error,omitempty"`
}

// handleSend triggers a flow for its receivers.
//
//	POST /send
//	{ "flow_id": "otp_sms", "id": "<caller's unique id>", "tenant_id": "42",
//	  "variables": { "code": "123456" }, "receivers": [ { "name": "Ada", "phone": "+250788000000" } ] }
//
// A request repeating an earlier id gets the earlier answer instead of a second
// send. Results are kept, so GET /sends/{id} can report later delivery.
func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	var req sendReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if msg := req.validate(); msg != "" {
		errJSON(w, http.StatusBadRequest, msg)
		return
	}
	resolved, status, msg := s.resolveSend(r.Context(), req)
	if status != 0 {
		errJSON(w, status, msg)
		return
	}
	id, earlier, err := s.sends.Begin(r.Context(), req.ID, req.TenantID, req.FlowID)
	switch {
	case errors.Is(err, sends.ErrInProgress), errors.Is(err, sends.ErrIDTaken):
		errJSON(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		s.log.Error("begin send", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	case earlier != nil:
		writeJSON(w, http.StatusOK, responseFor(earlier.ID, earlier.Status, earlier.Results))
		return
	}
	results := s.dispatchAll(r.Context(), id, req.TenantID, resolved)
	overall := sends.OverallStatus(results)
	// Recorded even if the caller hung up: the messages went out.
	if err := s.sends.Finish(context.WithoutCancel(r.Context()), id, overall); err != nil {
		s.log.Error("finish send", "send_id", id, "error", err)
	}
	writeJSON(w, http.StatusOK, responseFor(id, overall, results))
}

func (req *sendReq) validate() string {
	req.FlowID = strings.TrimSpace(req.FlowID)
	req.ID = strings.TrimSpace(req.ID)
	req.TenantID = strings.TrimSpace(req.TenantID)
	switch {
	case req.FlowID == "":
		return "flow_id is required"
	case len(req.ID) > maxSendIDLength:
		return "id is too long"
	case len(req.Receivers) == 0:
		return "at least one receiver is required"
	}
	return ""
}

// resolveSend loads the flow and works out every delivery. A non-zero status
// is the HTTP error to answer with.
func (s *Server) resolveSend(ctx context.Context, req sendReq) (map[string][]flow.ResolvedDelivery, int, string) {
	fc, err := s.loadFlow(ctx, req.FlowID)
	if errors.Is(err, errFlowNotFound) {
		return nil, http.StatusNotFound, "flow not found"
	}
	if err != nil {
		s.log.Error("load flow for send", "flow_id", req.FlowID, "error", err)
		return nil, http.StatusInternalServerError, "internal error"
	}
	resolved, err := flow.Resolve(fc, &flow.ReceiveRequest{
		FlowID: req.FlowID, ID: req.ID, Variables: req.Variables, Content: req.Content,
		ChannelContent: req.ChannelContent, ChannelVariables: req.ChannelVariables, Receivers: req.Receivers,
	})
	if err != nil {
		return nil, http.StatusBadRequest, err.Error() // the resolver's messages describe the request
	}
	return resolved, 0, ""
}

// dispatchAll sends every delivery and records each result as soon as it is
// known, so a provider's early delivery report finds its message. Keys are
// visited in order so results keep the same positions on every read.
func (s *Server) dispatchAll(ctx context.Context, sendID, tenantID string, resolved map[string][]flow.ResolvedDelivery) []sends.Result {
	store := context.WithoutCancel(ctx)
	results := make([]sends.Result, 0)
	for _, key := range slices.Sorted(maps.Keys(resolved)) {
		for _, del := range resolved[key] {
			res := s.deliver(ctx, deliveryFor(tenantID, del))
			if err := s.sends.Record(store, sendID, len(results), res); err != nil {
				s.log.Error("record send result", "send_id", sendID, "error", err)
			}
			results = append(results, res)
		}
	}
	return results
}

// handleGetSend answers GET /sends/{id} with the latest status of each result.
func (s *Server) handleGetSend(w http.ResponseWriter, r *http.Request) {
	send, err := s.sends.Get(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, sends.ErrNotFound) {
		errJSON(w, http.StatusNotFound, "send not found")
		return
	}
	if err != nil {
		s.log.Error("get send", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, responseFor(send.ID, send.Status, send.Results))
}

func responseFor(id, status string, results []sends.Result) sendResponse {
	out := sendResponse{ID: id, Status: status, Results: make([]sendDeliveryResult, 0, len(results))}
	for _, r := range results {
		out.Results = append(out.Results, sendDeliveryResult{
			Receiver: r.Receiver, Channel: r.Channel, Status: string(r.Status), ErrorCode: string(r.ErrorCode), Error: r.Error,
		})
	}
	return out
}
