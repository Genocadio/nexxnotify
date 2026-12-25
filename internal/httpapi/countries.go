package httpapi

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	db "github.com/nexxserve/nexxnotify/internal/db"
)

var countryRe = regexp.MustCompile(`^[A-Z]{2}$`)
var phoneCodeRe = regexp.MustCompile(`^[0-9]{1,5}$`)
var prefixRe = regexp.MustCompile(`^[0-9]{1,7}$`)

type countryView struct {
	ID          string `json:"id"`
	Code        string `json:"code"`
	PhoneCode   string `json:"phone_code"`
	TotalDigits int32  `json:"total_digits"`
}

type createCountryReq struct {
	Code        string `json:"code"`
	PhoneCode   string `json:"phone_code"`
	TotalDigits int32  `json:"total_digits"`
}

func (s *Server) createCountry(w http.ResponseWriter, r *http.Request) {
	var req createCountryReq
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Code = strings.ToUpper(strings.TrimSpace(req.Code))
	req.PhoneCode = strings.TrimPrefix(strings.TrimSpace(req.PhoneCode), "+")

	if !countryRe.MatchString(req.Code) {
		errJSON(w, http.StatusBadRequest, "code must be a 2-letter ISO country code")
		return
	}
	if !phoneCodeRe.MatchString(req.PhoneCode) {
		errJSON(w, http.StatusBadRequest, "phone_code must be 1-5 digits")
		return
	}
	if req.TotalDigits <= 0 {
		errJSON(w, http.StatusBadRequest, "total_digits must be > 0")
		return
	}

	country, err := s.queries.CreateCountry(r.Context(), db.CreateCountryParams{
		Code:        req.Code,
		PhoneCode:   req.PhoneCode,
		TotalDigits: req.TotalDigits,
	})
	if err != nil {
		if isUniqueViolation(err) {
			errJSON(w, http.StatusConflict, "country "+req.Code+" already exists")
			return
		}
		s.log.Error("create country", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusCreated, toCountryView(country))
}

func (s *Server) getCountry(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(chi.URLParam(r, "code"))
	country, err := s.queries.GetCountryByCode(r.Context(), code)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errJSON(w, http.StatusNotFound, "country not found")
			return
		}
		s.log.Error("get country", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, toCountryView(country))
}

func (s *Server) listCountries(w http.ResponseWriter, r *http.Request) {
	rows, err := s.queries.ListCountries(r.Context())
	if err != nil {
		s.log.Error("list countries", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	out := make([]countryView, 0, len(rows))
	for _, c := range rows {
		out = append(out, toCountryView(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{"countries": out})
}

func (s *Server) deleteCountry(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(chi.URLParam(r, "code"))
	n, err := s.queries.DeleteCountry(r.Context(), code)
	if err != nil {
		if isFKViolation(err) {
			errJSON(w, http.StatusConflict, "country is referenced by carriers or pricing")
			return
		}
		s.log.Error("delete country", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	if n == 0 {
		errJSON(w, http.StatusNotFound, "country not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func toCountryView(c db.Country) countryView {
	return countryView{
		ID:          c.ID.String(),
		Code:        c.Code,
		PhoneCode:   c.PhoneCode,
		TotalDigits: c.TotalDigits,
	}
}
