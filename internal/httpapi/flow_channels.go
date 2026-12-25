package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/nexxserve/nexxnotify/internal/db"
	"github.com/nexxserve/nexxnotify/internal/flow"
)

var errFlowNotFound = errors.New("flow not found")

var flowChannels = map[string]bool{"sms": true, "email": true, "fcm": true, "whatsapp": true}

type flowChannelView struct {
	ID                 string               `json:"id"`
	Channel            string               `json:"channel"`
	Enabled            bool                 `json:"enabled"`
	UsesTemplate       bool                 `json:"uses_template"`
	TemplateName       string               `json:"template_name,omitempty"`
	TemplateParamOrder []string             `json:"template_param_order,omitempty"`
	DefaultContent     *flow.MessageContent `json:"default_content,omitempty"`
	RequiredVariables  []string             `json:"required_variables"`
	ChannelConfig      map[string]any       `json:"channel_config,omitempty"`
}

type createFlowChannelReq struct {
	Channel            string               `json:"channel"`
	Enabled            *bool                `json:"enabled"`
	UsesTemplate       *bool                `json:"uses_template"`
	TemplateName       string               `json:"template_name"`
	TemplateParamOrder []string             `json:"template_param_order"`
	DefaultContent     *flow.MessageContent `json:"default_content"`
	RequiredVariables  []string             `json:"required_variables"`
	ChannelConfig      map[string]any       `json:"channel_config"`
}

func (req *createFlowChannelReq) validate() string {
	req.Channel = strings.ToLower(strings.TrimSpace(req.Channel))
	if req.Channel == "" {
		return "channel is required"
	}
	if !flowChannels[req.Channel] {
		return "channel must be one of sms, email, fcm, whatsapp"
	}
	return ""
}

func (s *Server) upsertFlowChannel(w http.ResponseWriter, r *http.Request) {
	flowID := chi.URLParam(r, "id")
	if _, err := s.queries.GetFlow(r.Context(), flowID); errors.Is(err, pgx.ErrNoRows) {
		errJSON(w, http.StatusNotFound, "flow not found")
		return
	} else if err != nil {
		s.serverError(w, "get flow", err)
		return
	}
	var req createFlowChannelReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if msg := req.validate(); msg != "" {
		errJSON(w, http.StatusBadRequest, msg)
		return
	}
	view, err := s.saveFlowChannel(r.Context(), flowID, req)
	if err != nil {
		s.serverError(w, "save flow channel", err)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (s *Server) deleteFlowChannel(w http.ResponseWriter, r *http.Request) {
	chID, err := uuid.Parse(chi.URLParam(r, "channelId"))
	if err != nil {
		errJSON(w, http.StatusBadRequest, "invalid channel id")
		return
	}
	ch, err := s.queries.GetFlowChannel(r.Context(), chID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && ch.FlowID != chi.URLParam(r, "id")) {
		errJSON(w, http.StatusNotFound, "channel not found")
		return
	}
	if err != nil {
		s.serverError(w, "get flow channel", err)
		return
	}
	n, err := s.queries.DeleteFlowChannel(r.Context(), chID)
	if err != nil {
		s.serverError(w, "delete flow channel", err)
		return
	}
	if n == 0 {
		errJSON(w, http.StatusNotFound, "channel not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// saveFlowChannel stores a validated channel request.
func (s *Server) saveFlowChannel(ctx context.Context, flowID string, req createFlowChannelReq) (flowChannelView, error) {
	params := db.UpsertFlowChannelParams{
		FlowID: flowID, Channel: req.Channel, Enabled: valueOr(req.Enabled, true), UsesTemplate: valueOr(req.UsesTemplate, false),
		TemplateName: pgtype.Text{String: req.TemplateName, Valid: req.TemplateName != ""},
	}
	encoded := []struct {
		dst *[]byte
		v   any
	}{
		{&params.TemplateParamOrder, req.TemplateParamOrder},
		{&params.DefaultContent, req.DefaultContent},
		{&params.RequiredVariables, req.RequiredVariables},
		{&params.ChannelConfig, req.ChannelConfig},
	}
	for _, e := range encoded {
		raw, err := json.Marshal(e.v)
		if err != nil {
			return flowChannelView{}, fmt.Errorf("encode channel %s: %w", req.Channel, err)
		}
		*e.dst = raw
	}
	row, err := s.queries.UpsertFlowChannel(ctx, params)
	if err != nil {
		return flowChannelView{}, fmt.Errorf("upsert flow channel: %w", err)
	}
	return flowChannelDBToView(row)
}

func (s *Server) flowChannelViews(r *http.Request, flowID string) ([]flowChannelView, error) {
	rows, err := s.queries.ListFlowChannels(r.Context(), flowID)
	if err != nil {
		return nil, err
	}
	views := make([]flowChannelView, 0, len(rows))
	for _, row := range rows {
		view, err := flowChannelDBToView(row)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	return views, nil
}

func flowChannelDBToView(ch db.FlowChannel) (flowChannelView, error) {
	cfg, err := channelConfigOf(ch)
	if err != nil {
		return flowChannelView{}, err
	}
	return flowChannelView{
		ID: ch.ID.String(), Channel: ch.Channel, Enabled: ch.Enabled, UsesTemplate: ch.UsesTemplate,
		TemplateName: cfg.TemplateName, DefaultContent: cfg.DefaultContent, RequiredVariables: cfg.RequiredVariables,
		TemplateParamOrder: cfg.TemplateParamOrder, ChannelConfig: cfg.ChannelConfig,
	}, nil
}

// channelConfigOf decodes a stored channel. A column that does not parse is an
// error: sending with half a configuration would be worse than not sending.
func channelConfigOf(ch db.FlowChannel) (flow.ChannelConfig, error) {
	dc, err := flow.ParseDefaultContent(ch.DefaultContent)
	if err != nil {
		return flow.ChannelConfig{}, fmt.Errorf("channel %s default content: %w", ch.ID, err)
	}
	rv, err := flow.ParseRequiredVariables(ch.RequiredVariables)
	if err != nil {
		return flow.ChannelConfig{}, fmt.Errorf("channel %s required variables: %w", ch.ID, err)
	}
	tpo, err := flow.ParseTemplateParamOrder(ch.TemplateParamOrder)
	if err != nil {
		return flow.ChannelConfig{}, fmt.Errorf("channel %s template parameters: %w", ch.ID, err)
	}
	cc, err := flow.ParseChannelConfig(ch.ChannelConfig)
	if err != nil {
		return flow.ChannelConfig{}, fmt.Errorf("channel %s config: %w", ch.ID, err)
	}
	return flow.ChannelConfig{
		Channel: ch.Channel, Enabled: ch.Enabled, UsesTemplate: ch.UsesTemplate, TemplateName: ch.TemplateName.String,
		DefaultContent: dc, RequiredVariables: rv, TemplateParamOrder: tpo, ChannelConfig: cc,
	}, nil
}

// loadFlow reads a flow and its channels for sending.
func (s *Server) loadFlow(ctx context.Context, flowID string) (*flow.FlowConfig, error) {
	row, err := s.queries.GetFlow(ctx, flowID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errFlowNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get flow: %w", err)
	}
	input, err := flow.ParseInputContract(row.InputContract)
	if err != nil {
		return nil, fmt.Errorf("flow %s input contract: %w", flowID, err)
	}
	channels, err := s.queries.ListFlowChannels(ctx, flowID)
	if err != nil {
		return nil, fmt.Errorf("list flow channels: %w", err)
	}
	fc := &flow.FlowConfig{ID: row.ID, Name: row.Name, Active: row.Active, Input: input, Channels: make([]flow.ChannelConfig, 0, len(channels))}
	for _, ch := range channels {
		cfg, err := channelConfigOf(ch)
		if err != nil {
			return nil, err
		}
		fc.Channels = append(fc.Channels, cfg)
	}
	return fc, nil
}
