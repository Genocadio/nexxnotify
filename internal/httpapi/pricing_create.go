package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/nexxserve/nexxnotify/internal/db"
)

var validPricingChannels = map[string]bool{"sms": true, "whatsapp": true, "email": true}

var validResetPeriods = map[string]bool{
	"MONTHLY": true, "QUARTERLY": true, "YEARLY": true, "LIFETIME": true, "CUSTOM": true,
}

var tierPriceRe = regexp.MustCompile(`^\d+(\.\d{1,6})?$`)

type tierInput struct {
	MinVolume int64  `json:"min_volume"`
	MaxVolume int64  `json:"max_volume"`
	TierPrice string `json:"tier_price"`
}

type createPricingReq struct {
	Provider          string      `json:"provider"`
	Channel           string      `json:"channel"`
	CountryCode       string      `json:"country_code"`
	CarrierID         string      `json:"carrier_id"`
	VolumeResetPeriod string      `json:"volume_reset_period"`
	VolumeResetDays   *int32      `json:"volume_reset_days"`
	VolumeResetAnchor string      `json:"volume_reset_anchor"`
	Tiers             []tierInput `json:"tiers"`
}

// requestError is a problem with the request, answered with its status.
type requestError struct {
	status int
	msg    string
}

func (e *requestError) Error() string { return e.msg }

func badRequest(msg string) error { return &requestError{status: http.StatusBadRequest, msg: msg} }

func (s *Server) createPricing(w http.ResponseWriter, r *http.Request) {
	var req createPricingReq
	if !decodeJSON(w, r, &req) {
		return
	}
	params, err := s.pricingParams(r.Context(), &req)
	if err == nil && len(req.Tiers) > 0 {
		if msg := validateTierRanges(req.Tiers); msg != "" {
			err = badRequest(msg)
		}
	}
	var reqErr *requestError
	if errors.As(err, &reqErr) {
		errJSON(w, reqErr.status, reqErr.msg)
		return
	}
	if err != nil {
		s.serverError(w, "check pricing", err)
		return
	}
	id, tiers, err := s.savePricing(r.Context(), params, req.Tiers)
	if isUniqueViolation(err) {
		errJSON(w, http.StatusConflict, "pricing rule already exists for this provider/channel/country/carrier")
		return
	}
	if err != nil {
		s.serverError(w, "create pricing", err)
		return
	}
	fresh, err := s.queries.GetPricing(r.Context(), id)
	if err != nil {
		s.serverError(w, "reload pricing", err)
		return
	}
	writeJSON(w, http.StatusCreated, pricingGetRowToView(fresh, tiers))
}

// pricingParams validates a request into the row to create.
func (s *Server) pricingParams(ctx context.Context, req *createPricingReq) (db.CreatePricingParams, error) {
	req.Provider = strings.ToLower(strings.TrimSpace(req.Provider))
	req.Channel = strings.ToLower(strings.TrimSpace(req.Channel))
	period := firstNonEmpty(strings.ToUpper(strings.TrimSpace(req.VolumeResetPeriod)), "MONTHLY")
	if _, err := s.queries.GetProvider(ctx, req.Provider); errors.Is(err, pgx.ErrNoRows) {
		return db.CreatePricingParams{}, badRequest("unknown provider " + req.Provider)
	} else if err != nil {
		return db.CreatePricingParams{}, fmt.Errorf("resolve provider: %w", err)
	}
	if !validPricingChannels[req.Channel] {
		return db.CreatePricingParams{}, badRequest("channel must be one of sms, whatsapp, email")
	}
	if !validResetPeriods[period] {
		return db.CreatePricingParams{}, badRequest("volume_reset_period must be one of MONTHLY, QUARTERLY, YEARLY, LIFETIME, CUSTOM")
	}
	days, anchor, err := resetWindow(period, req.VolumeResetDays, req.VolumeResetAnchor)
	if err != nil {
		return db.CreatePricingParams{}, err
	}
	countryID, carrierID, err := s.pricingTarget(ctx, req.Channel, strings.ToUpper(strings.TrimSpace(req.CountryCode)), req.CarrierID)
	if err != nil {
		return db.CreatePricingParams{}, err
	}
	return db.CreatePricingParams{
		ProviderID: req.Provider, Channel: req.Channel, CountryID: countryID, CarrierID: carrierID,
		VolumeResetPeriod: period, VolumeResetDays: days, VolumeResetAnchor: anchor,
	}, nil
}

func resetWindow(period string, days *int32, anchor string) (pgtype.Int4, pgtype.Date, error) {
	if period != "CUSTOM" {
		if days != nil || anchor != "" {
			return pgtype.Int4{}, pgtype.Date{}, badRequest("volume_reset_days/anchor are only allowed for CUSTOM period")
		}
		return pgtype.Int4{}, pgtype.Date{}, nil
	}
	if days == nil || *days <= 0 {
		return pgtype.Int4{}, pgtype.Date{}, badRequest("volume_reset_days is required and must be > 0 for CUSTOM period")
	}
	window := pgtype.Int4{Int32: *days, Valid: true}
	if anchor == "" {
		return window, pgtype.Date{}, nil
	}
	t, err := time.Parse("2006-01-02", anchor)
	if err != nil {
		return pgtype.Int4{}, pgtype.Date{}, badRequest("volume_reset_anchor must be a date formatted YYYY-MM-DD")
	}
	return window, pgtype.Date{Time: t.UTC(), Valid: true}, nil
}

// pricingTarget resolves the country and optional carrier a rule applies to.
// Email has neither.
func (s *Server) pricingTarget(ctx context.Context, channel, countryCode, carrierID string) (*uuid.UUID, *uuid.UUID, error) {
	if channel == "email" {
		if countryCode != "" || carrierID != "" {
			return nil, nil, badRequest("email pricing has no country/carrier data; omit country_code and carrier_id")
		}
		return nil, nil, nil
	}
	if countryCode == "" {
		return nil, nil, badRequest("country_code is required for " + channel + " pricing")
	}
	country, err := s.queries.GetCountryByCode(ctx, countryCode)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, &requestError{status: http.StatusNotFound, msg: "unknown country " + countryCode}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("resolve country: %w", err)
	}
	if carrierID == "" {
		return &country.ID, nil, nil
	}
	cid, err := uuid.Parse(carrierID)
	if err != nil {
		return nil, nil, badRequest("carrier_id must be a UUID")
	}
	carrier, err := s.queries.GetCarrier(ctx, cid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, &requestError{status: http.StatusNotFound, msg: "unknown carrier"}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("resolve carrier: %w", err)
	}
	if carrier.CountryID != country.ID {
		return nil, nil, badRequest("carrier does not belong to country " + countryCode)
	}
	return &country.ID, &cid, nil
}

// savePricing creates the rule and its tiers in one transaction, so a failed
// tier never leaves a rule without them.
func (s *Server) savePricing(ctx context.Context, params db.CreatePricingParams, tiers []tierInput) (uuid.UUID, []tierView, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("begin: %w", err)
	}
	defer s.rollback(ctx, tx)
	q := s.queries.WithTx(tx)
	row, err := q.CreatePricing(ctx, params)
	if err != nil {
		return uuid.Nil, nil, err
	}
	views := make([]tierView, 0, len(tiers))
	for _, t := range tiers {
		tier, err := q.CreateTier(ctx, db.CreateTierParams{PricingID: row.ID, MinVolume: t.MinVolume, MaxVolume: t.MaxVolume, TierPrice: t.TierPrice})
		if err != nil {
			return uuid.Nil, nil, fmt.Errorf("create tier: %w", err)
		}
		views = append(views, toTierView(tier))
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, nil, fmt.Errorf("commit: %w", err)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].MinVolume < views[j].MinVolume })
	return row.ID, views, nil
}

func (s *Server) rollback(ctx context.Context, tx pgx.Tx) {
	// After a commit this reports ErrTxClosed, which is expected.
	if err := tx.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		s.log.Warn("rollback", "error", err)
	}
}

func validateTierRanges(tiers []tierInput) string {
	sorted := make([]tierInput, len(tiers))
	copy(sorted, tiers)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].MinVolume < sorted[j].MinVolume })
	for i, t := range sorted {
		if t.MinVolume < 0 || t.MaxVolume <= t.MinVolume {
			return "tier " + strconv.Itoa(i) + ": need 0 <= min_volume < max_volume"
		}
		if !tierPriceRe.MatchString(strings.TrimSpace(t.TierPrice)) {
			return "tier " + strconv.Itoa(i) + ": tier_price must be a decimal with up to 6 places"
		}
		if i > 0 && sorted[i-1].MaxVolume >= t.MinVolume {
			return "tier " + strconv.Itoa(i) + ": volume ranges must not overlap"
		}
	}
	return ""
}
