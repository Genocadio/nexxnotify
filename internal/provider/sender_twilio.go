package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// SendSMS sends an SMS via the Twilio REST API.
func (p *Twilio) SendSMS(ctx context.Context, msg SMSMessage) (SendResult, error) {
	return p.sendMessage(ctx, first(p.cfg.SMSFrom, msg.From), msg.To, msg.Body)
}

// SendWhatsApp sends a WhatsApp message via the Twilio API.
func (p *Twilio) SendWhatsApp(ctx context.Context, msg SMSMessage) (SendResult, error) {
	return p.sendMessage(ctx, first(p.cfg.WhatsAppFrom, msg.From), msg.To, msg.Body)
}

type twilioMessage struct {
	SID string `json:"sid"`
}

type twilioError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// sendMessage posts one message. The result's Message is Twilio's message SID,
// which its delivery reports refer to.
func (p *Twilio) sendMessage(ctx context.Context, from, to, body string) (SendResult, error) {
	if p.cfg.AccountSID == "" || p.cfg.AuthToken == "" {
		return SendResult{}, fmt.Errorf("twilio: credentials not configured")
	}
	data := url.Values{}
	data.Set("From", from)
	data.Set("To", to)
	data.Set("Body", body)
	if p.cfg.StatusCallbackURL != "" {
		data.Set("StatusCallback", p.cfg.StatusCallbackURL)
	}
	apiURL := fmt.Sprintf("https://api.twilio.com/2010-04-01/Accounts/%s/Messages.json", url.PathEscape(p.cfg.AccountSID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, strings.NewReader(data.Encode()))
	if err != nil {
		return SendResult{}, fmt.Errorf("twilio: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(p.cfg.AccountSID, p.cfg.AuthToken)

	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return SendResult{}, fmt.Errorf("twilio: send request: %w", err)
	}
	respBody, err := readResponse(resp)
	if err != nil {
		return SendResult{}, fmt.Errorf("twilio: %w", err)
	}
	if resp.StatusCode >= 300 {
		return SendResult{}, twilioFailure(resp.StatusCode, respBody)
	}
	var sent twilioMessage
	if err := json.Unmarshal(respBody, &sent); err != nil {
		return SendResult{}, fmt.Errorf("twilio: decode response: %w", err)
	}
	return SendResult{OK: true, Message: sent.SID}, nil
}

// twilioFailure turns an API error into a Rejection when Twilio's error code
// says the recipient is the problem, else a plain error (retried when 5xx/429).
func twilioFailure(status int, body []byte) error {
	var apiErr twilioError
	if err := json.Unmarshal(body, &apiErr); err == nil && apiErr.Code != 0 {
		if code, ok := TwilioErrorCode(apiErr.Code); ok {
			return fmt.Errorf("twilio: %w", &Rejection{Code: code, Reason: apiErr.Message})
		}
		return fmt.Errorf("twilio: API error %d: code %d: %s", status, apiErr.Code, apiErr.Message)
	}
	return fmt.Errorf("twilio: API error %d", status)
}

// TwilioErrorCode maps a Twilio error code (from the API or a delivery report)
// to the delivery vocabulary. ok is false for codes about the account or the
// request rather than the recipient.
func TwilioErrorCode(code int) (ErrorCode, bool) {
	switch code {
	case 21211, 21214, 21217, 21401, 21407, 21614, 30005, 30006:
		return InvalidRecipient, true
	case 21610, 30004, 30007:
		return Blocked, true
	case 30003:
		return Expired, true
	case 30001, 30002, 30008:
		return Undeliverable, true
	}
	return "", false
}

func first(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
