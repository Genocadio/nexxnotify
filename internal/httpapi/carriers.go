package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "github.com/nexxserve/nexxnotify/internal/db"
)

type carrierView struct {
	ID          string   `json:"id"`
	CountryCode string   `json:"country_code"`
	Name        string   `json:"name"`
	Prefixes    []string `json:"prefixes"`
}

type createCarrierReq struct {
	CountryCode string   `json:"country_code"`
	Name        string   `json:"name"`
	Prefixes    []string `json:"prefixes"`
}

func (s *Server) createCarrier(w http.ResponseWriter, r *http.Request) {
	var req createCarrierReq
	if !decodeJSON(w, r, &req) {
		return
	}
	req.CountryCode = strings.ToUpper(strings.TrimSpace(req.CountryCode))
	req.Name = strings.TrimSpace(req.Name)

	if !countryRe.MatchString(req.CountryCode) {
		errJSON(w, http.StatusBadRequest, "country_code must be a 2-letter ISO country code")
		return
	}
	if req.Name == "" {
		errJSON(w, http.StatusBadRequest, "name is required")
		return
	}
	if len(req.Prefixes) == 0 {
		errJSON(w, http.StatusBadRequest, "at least one prefix is required")
		return
	}
	for i, p := range req.Prefixes {
		if !prefixRe.MatchString(strings.TrimSpace(p)) {
			errJSON(w, http.StatusBadRequest, "prefix "+strconv.Itoa(i)+" must be 1-7 digits")
			return
		}
		req.Prefixes[i] = strings.TrimSpace(p)
	}

	country, err := s.queries.GetCountryByCode(r.Context(), req.CountryCode)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errJSON(w, http.StatusNotFound, "unknown country "+req.CountryCode)
			return
		}
		s.log.Error("resolve country", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}

	prefixes, err := json.Marshal(req.Prefixes)
	if err != nil {
		errJSON(w, http.StatusBadRequest, "invalid prefixes")
		return
	}
	carrier, err := s.queries.CreateCarrier(r.Context(), db.CreateCarrierParams{
		CountryID: country.ID,
		Name:      req.Name,
		Prefixes:  prefixes,
	})
	if err != nil {
		if isUniqueViolation(err) {
			errJSON(w, http.StatusConflict, "carrier already exists for this country")
			return
		}
		s.log.Error("create carrier", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}

	s.writeCarrier(w, http.StatusCreated, carrier.ID, carrier.Name, carrier.Prefixes, country.Code)
}

func (s *Server) getCarrier(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		errJSON(w, http.StatusBadRequest, "invalid carrier id")
		return
	}
	row, err := s.queries.GetCarrier(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errJSON(w, http.StatusNotFound, "carrier not found")
			return
		}
		s.log.Error("get carrier", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.writeCarrier(w, http.StatusOK, row.ID, row.Name, row.Prefixes, row.CountryCode)
}

func (s *Server) listCarriers(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("country")))
	if code == "" {
		errJSON(w, http.StatusBadRequest, "country query parameter is required")
		return
	}
	country, err := s.queries.GetCountryByCode(r.Context(), code)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errJSON(w, http.StatusNotFound, "unknown country "+code)
			return
		}
		s.log.Error("resolve country", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	rows, err := s.queries.ListCarriersByCountry(r.Context(), country.ID)
	if err != nil {
		s.log.Error("list carriers", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	out := make([]carrierView, 0, len(rows))
	for _, row := range rows {
		view, err := carrierToView(row.ID, row.Name, row.Prefixes, row.CountryCode)
		if err != nil {
			s.serverError(w, "read carrier", err)
			return
		}
		out = append(out, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"carriers": out})
}

func (s *Server) deleteCarrier(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		errJSON(w, http.StatusBadRequest, "invalid carrier id")
		return
	}
	n, err := s.queries.DeleteCarrier(r.Context(), id)
	if err != nil {
		if isFKViolation(err) {
			errJSON(w, http.StatusConflict, "carrier is referenced by pricing")
			return
		}
		s.log.Error("delete carrier", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	if n == 0 {
		errJSON(w, http.StatusNotFound, "carrier not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) writeCarrier(w http.ResponseWriter, status int, id uuid.UUID, name string, prefixes []byte, countryCode string) {
	view, err := carrierToView(id, name, prefixes, countryCode)
	if err != nil {
		s.serverError(w, "read carrier", err)
		return
	}
	writeJSON(w, status, view)
}

func carrierToView(id uuid.UUID, name string, prefixes []byte, countryCode string) (carrierView, error) {
	list := []string{}
	if len(prefixes) > 0 {
		if err := json.Unmarshal(prefixes, &list); err != nil {
			return carrierView{}, fmt.Errorf("carrier %s prefixes: %w", id, err)
		}
	}
	if list == nil {
		list = []string{}
	}
	return carrierView{ID: id.String(), CountryCode: countryCode, Name: name, Prefixes: list}, nil
}
