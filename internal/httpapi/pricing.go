package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/nexxserve/nexxnotify/internal/db"
)

type tierView struct {
	ID        string `json:"id"`
	MinVolume int64  `json:"min_volume"`
	MaxVolume int64  `json:"max_volume"`
	TierPrice string `json:"tier_price"`
}

type pricingView struct {
	ID                uuid.UUID  `json:"id"`
	Provider          string     `json:"provider"`
	Channel           string     `json:"channel"`
	CountryCode       *string    `json:"country_code"`
	CarrierName       *string    `json:"carrier_name"`
	VolumeResetPeriod string     `json:"volume_reset_period"`
	VolumeResetDays   *int32     `json:"volume_reset_days"`
	VolumeResetAnchor *string    `json:"volume_reset_anchor"`
	Tiers             []tierView `json:"tiers,omitempty"`
}

func (s *Server) getPricing(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		errJSON(w, http.StatusBadRequest, "invalid pricing id")
		return
	}
	row, err := s.queries.GetPricing(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errJSON(w, http.StatusNotFound, "pricing rule not found")
			return
		}
		s.log.Error("get pricing", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	tiers, err := s.queries.ListTiersByPricing(r.Context(), id)
	if err != nil {
		s.log.Error("list tiers", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	tierViews := make([]tierView, 0, len(tiers))
	for _, t := range tiers {
		tierViews = append(tierViews, toTierView(t))
	}
	writeJSON(w, http.StatusOK, pricingGetRowToView(row, tierViews))
}

func (s *Server) listPricing(w http.ResponseWriter, r *http.Request) {
	params := db.ListPricingParams{}
	if v := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("provider"))); v != "" {
		params.ProviderID = pgtype.Text{String: v, Valid: true}
	}
	if v := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("channel"))); v != "" {
		params.Channel = pgtype.Text{String: v, Valid: true}
	}
	if v := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("country"))); v != "" {
		params.CountryCode = pgtype.Text{String: v, Valid: true}
	}
	rows, err := s.queries.ListPricing(r.Context(), params)
	if err != nil {
		s.log.Error("list pricing", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	out := make([]pricingView, 0, len(rows))
	for _, row := range rows {
		out = append(out, pricingListRowToView(row))
	}
	writeJSON(w, http.StatusOK, map[string]any{"pricing": out})
}

func (s *Server) addTier(w http.ResponseWriter, r *http.Request) {
	pricingID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		errJSON(w, http.StatusBadRequest, "invalid pricing id")
		return
	}
	var in tierInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if msg := validateTierRanges([]tierInput{in}); msg != "" {
		errJSON(w, http.StatusBadRequest, msg)
		return
	}
	existing, err := s.queries.ListTiersByPricing(r.Context(), pricingID)
	if err != nil {
		s.log.Error("list tiers", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	for _, t := range existing {
		if in.MinVolume <= t.MaxVolume && t.MinVolume <= in.MaxVolume {
			errJSON(w, http.StatusConflict, "tier overlaps existing range ["+itoa(t.MinVolume)+","+itoa(t.MaxVolume)+"]")
			return
		}
	}
	tier, err := s.queries.CreateTier(r.Context(), db.CreateTierParams{
		PricingID: pricingID,
		MinVolume: in.MinVolume,
		MaxVolume: in.MaxVolume,
		TierPrice: in.TierPrice,
	})
	if err != nil {
		if isFKViolation(err) {
			errJSON(w, http.StatusNotFound, "pricing rule not found")
			return
		}
		s.log.Error("create tier", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusCreated, toTierView(tier))
}

func (s *Server) deleteTier(w http.ResponseWriter, r *http.Request) {
	pricingID, err1 := uuid.Parse(chi.URLParam(r, "id"))
	tierID, err2 := uuid.Parse(chi.URLParam(r, "tierId"))
	if err1 != nil || err2 != nil {
		errJSON(w, http.StatusBadRequest, "invalid id")
		return
	}
	n, err := s.queries.DeleteTier(r.Context(), db.DeleteTierParams{ID: tierID, PricingID: pricingID})
	if err != nil {
		s.log.Error("delete tier", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	if n == 0 {
		errJSON(w, http.StatusNotFound, "tier not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deletePricing(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		errJSON(w, http.StatusBadRequest, "invalid pricing id")
		return
	}
	n, err := s.queries.DeletePricing(r.Context(), id)
	if err != nil {
		s.log.Error("delete pricing", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	if n == 0 {
		errJSON(w, http.StatusNotFound, "pricing rule not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func toTierView(t db.ProviderCountryPricingTier) tierView {
	return tierView{ID: t.ID.String(), MinVolume: t.MinVolume, MaxVolume: t.MaxVolume, TierPrice: t.TierPrice}
}

func nullableText(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	v := t.String
	return &v
}

func nullableInt4(v pgtype.Int4) *int32 {
	if !v.Valid {
		return nil
	}
	n := v.Int32
	return &n
}

func nullableDate(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	v := d.Time.Format("2006-01-02")
	return &v
}

func pricingGetRowToView(row db.GetPricingRow, tiers []tierView) pricingView {
	return pricingView{
		ID:                row.ID,
		Provider:          row.ProviderID,
		Channel:           row.Channel,
		CountryCode:       nullableText(row.CountryCode),
		CarrierName:       nullableText(row.CarrierName),
		VolumeResetPeriod: row.VolumeResetPeriod,
		VolumeResetDays:   nullableInt4(row.VolumeResetDays),
		VolumeResetAnchor: nullableDate(row.VolumeResetAnchor),
		Tiers:             tiers,
	}
}

func pricingListRowToView(row db.ListPricingRow) pricingView {
	return pricingView{
		ID:                row.ID,
		Provider:          row.ProviderID,
		Channel:           row.Channel,
		CountryCode:       nullableText(row.CountryCode),
		CarrierName:       nullableText(row.CarrierName),
		VolumeResetPeriod: row.VolumeResetPeriod,
		VolumeResetDays:   nullableInt4(row.VolumeResetDays),
		VolumeResetAnchor: nullableDate(row.VolumeResetAnchor),
	}
}
