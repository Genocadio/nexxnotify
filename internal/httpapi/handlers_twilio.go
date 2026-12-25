package httpapi

import (
	"errors"
	"net/http"

	"github.com/nexxserve/nexxnotify/internal/notifyconfig"
	"github.com/nexxserve/nexxnotify/internal/provider"
	"github.com/nexxserve/nexxnotify/internal/sends"
)

// handleTwilioStatus receives Twilio's delivery reports (the StatusCallback
// given with each message). It is public, so a report counts only when
// X-Twilio-Signature verifies with the auth token of the account that sent it.
func (s *Server) handleTwilioStatus(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		errJSON(w, http.StatusBadRequest, "invalid form body")
		return
	}
	ref, err := s.sends.FindMessage(r.Context(), "twilio", r.PostForm.Get("MessageSid"))
	if errors.Is(err, sends.ErrNotFound) {
		w.WriteHeader(http.StatusNoContent) // not ours, or long pruned: nothing to do
		return
	}
	if err != nil {
		s.log.Error("find twilio message", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	token, err := s.twilioAuthToken(r, ref)
	if err != nil {
		s.log.Error("twilio auth token for report", "error", err)
		errJSON(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !provider.ValidTwilioSignature(token, s.twilio.statusURL, r.PostForm, r.Header.Get("X-Twilio-Signature")) {
		s.log.Warn("rejected twilio report: bad signature", "client_ip", clientIP(r, s.trusted).String())
		errJSON(w, http.StatusForbidden, "forbidden")
		return
	}
	report, ok := sends.TwilioReport(r.PostForm.Get("MessageStatus"), r.PostForm.Get("ErrorCode"))
	if ok {
		if _, err := s.sends.Apply(r.Context(), ref.ResultID, report, s.notify); err != nil {
			s.log.Error("apply twilio report", "error", err)
			errJSON(w, http.StatusInternalServerError, "internal error") // Twilio retries
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// twilioAuthToken is the token of the account that sent the message: its
// profile's, or the environment's when it was sent without a profile.
func (s *Server) twilioAuthToken(r *http.Request, ref sends.MessageRef) (string, error) {
	if ref.ProfileID == nil {
		return s.twilio.authToken, nil
	}
	cfg, err := s.config.ProfileConfig(r.Context(), *ref.ProfileID)
	if errors.Is(err, notifyconfig.ErrNotFound) {
		return "", nil // the profile is gone, so the report cannot be verified
	}
	if err != nil {
		return "", err
	}
	return cfg["auth_token"], nil
}
