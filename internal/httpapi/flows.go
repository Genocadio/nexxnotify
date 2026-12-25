package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	db "github.com/nexxserve/nexxnotify/internal/db"
	"github.com/nexxserve/nexxnotify/internal/flow"
)

const timeLayout = "2006-01-02T15:04:05Z"

type flowView struct {
	ID            string             `json:"id"`
	Name          string             `json:"name"`
	Active        bool               `json:"active"`
	InputContract flow.InputContract `json:"input"`
	Channels      []flowChannelView  `json:"channels,omitempty"`
	CreatedAt     string             `json:"created_at"`
	UpdatedAt     string             `json:"updated_at"`
}

type createFlowReq struct {
	ID            string                 `json:"id"`
	Name          string                 `json:"name"`
	Active        *bool                  `json:"active"`
	InputContract *flow.InputContract    `json:"input"`
	Channels      []createFlowChannelReq `json:"channels"`
}

type updateFlowReq struct {
	Name          *string             `json:"name"`
	Active        *bool               `json:"active"`
	InputContract *flow.InputContract `json:"input"`
}

func (s *Server) createFlow(w http.ResponseWriter, r *http.Request) {
	var req createFlowReq
	if !decodeJSON(w, r, &req) {
		return
	}
	req.ID, req.Name = strings.TrimSpace(req.ID), strings.TrimSpace(req.Name)
	if msg := req.validate(); msg != "" {
		errJSON(w, http.StatusBadRequest, msg)
		return
	}
	inputContract, err := json.Marshal(valueOr(req.InputContract, flow.InputContract{}))
	if err != nil {
		errJSON(w, http.StatusBadRequest, "invalid input contract")
		return
	}
	flowRow, err := s.queries.CreateFlow(r.Context(), db.CreateFlowParams{
		ID: req.ID, Name: req.Name, Active: valueOr(req.Active, true), InputContract: inputContract,
	})
	if isUniqueViolation(err) {
		errJSON(w, http.StatusConflict, "flow with id "+req.ID+" already exists")
		return
	}
	if err != nil {
		s.serverError(w, "create flow", err)
		return
	}
	views := make([]flowChannelView, 0, len(req.Channels))
	for _, chReq := range req.Channels {
		view, err := s.saveFlowChannel(r.Context(), req.ID, chReq)
		if err != nil {
			s.serverError(w, "save flow channel", err)
			return
		}
		views = append(views, view)
	}
	s.writeFlow(w, http.StatusCreated, flowRow, views)
}

// validate checks the whole request, channels included, before anything is
// saved, so a bad channel never leaves a half-created flow behind.
func (req *createFlowReq) validate() string {
	if req.ID == "" {
		return "id is required"
	}
	if req.Name == "" {
		return "name is required"
	}
	for i := range req.Channels {
		if msg := req.Channels[i].validate(); msg != "" {
			return msg
		}
	}
	return ""
}

func (s *Server) getFlow(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	flowRow, err := s.queries.GetFlow(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		errJSON(w, http.StatusNotFound, "flow not found")
		return
	}
	if err != nil {
		s.serverError(w, "get flow", err)
		return
	}
	views, err := s.flowChannelViews(r, id)
	if err != nil {
		s.serverError(w, "list flow channels", err)
		return
	}
	s.writeFlow(w, http.StatusOK, flowRow, views)
}

func (s *Server) listFlows(w http.ResponseWriter, r *http.Request) {
	rows, err := s.queries.ListFlows(r.Context())
	if err != nil {
		s.serverError(w, "list flows", err)
		return
	}
	out := make([]flowView, 0, len(rows))
	for _, row := range rows {
		views, err := s.flowChannelViews(r, row.ID)
		if err != nil {
			s.serverError(w, "list flow channels", err)
			return
		}
		view, err := flowRowToView(row, views)
		if err != nil {
			s.serverError(w, "read flow", err)
			return
		}
		out = append(out, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"flows": out})
}

func (s *Server) updateFlow(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	existing, err := s.queries.GetFlow(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		errJSON(w, http.StatusNotFound, "flow not found")
		return
	}
	if err != nil {
		s.serverError(w, "get flow", err)
		return
	}
	var req updateFlowReq
	if !decodeJSON(w, r, &req) {
		return
	}
	inputContract := existing.InputContract
	if req.InputContract != nil {
		if inputContract, err = json.Marshal(req.InputContract); err != nil {
			errJSON(w, http.StatusBadRequest, "invalid input contract")
			return
		}
	}
	err = s.queries.UpdateFlow(r.Context(), db.UpdateFlowParams{
		ID: id, Name: valueOr(req.Name, existing.Name), Active: valueOr(req.Active, existing.Active), InputContract: inputContract,
	})
	if err != nil {
		s.serverError(w, "update flow", err)
		return
	}
	s.getFlow(w, r)
}

func (s *Server) deleteFlow(w http.ResponseWriter, r *http.Request) {
	n, err := s.queries.DeleteFlow(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.serverError(w, "delete flow", err)
		return
	}
	if n == 0 {
		errJSON(w, http.StatusNotFound, "flow not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) writeFlow(w http.ResponseWriter, status int, row db.Flow, channels []flowChannelView) {
	view, err := flowRowToView(row, channels)
	if err != nil {
		s.serverError(w, "read flow", err)
		return
	}
	writeJSON(w, status, view)
}

func flowRowToView(f db.Flow, channels []flowChannelView) (flowView, error) {
	ic, err := flow.ParseInputContract(f.InputContract)
	if err != nil {
		return flowView{}, fmt.Errorf("flow %s: %w", f.ID, err)
	}
	return flowView{
		ID: f.ID, Name: f.Name, Active: f.Active, InputContract: ic, Channels: channels,
		CreatedAt: f.CreatedAt.Time.Format(timeLayout), UpdatedAt: f.UpdatedAt.Time.Format(timeLayout),
	}, nil
}

func valueOr[T any](p *T, fallback T) T {
	if p == nil {
		return fallback
	}
	return *p
}

// serverError logs err and answers a generic 500.
func (s *Server) serverError(w http.ResponseWriter, what string, err error) {
	s.log.Error(what, "error", err)
	errJSON(w, http.StatusInternalServerError, "internal error")
}
