package provider

import (
	"errors"
	"fmt"
	"net/textproto"
	"net/url"
	"strings"
	"testing"
)

func TestTwilioSignatureMatchesTwilioExample(t *testing.T) {
	// The example from Twilio's request-validation docs and SDK tests.
	form := url.Values{
		"CallSid": {"CA1234567890ABCDE"},
		"Caller":  {"+14158675309"},
		"Digits":  {"1234"},
		"From":    {"+14158675309"},
		"To":      {"+18005551212"},
	}
	const fullURL = "https://mycompany.com/myapp.php?foo=1&bar=2"
	const signature = "RSOYDt4T1cUTdK1PDd93/VVr8B8="
	if !ValidTwilioSignature("12345", fullURL, form, signature) {
		t.Fatal("Twilio's own example did not verify")
	}
	tests := []struct {
		name, token, url, sig string
		form                  url.Values
	}{
		{"wrong token", "54321", fullURL, signature, form},
		{"other url", "12345", "https://mycompany.com/other", signature, form},
		{"changed field", "12345", fullURL, signature, url.Values{"CallSid": {"CA0"}}},
		{"empty signature", "12345", fullURL, "", form},
		{"no token", "", fullURL, signature, form},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if ValidTwilioSignature(tt.token, tt.url, tt.form, tt.sig) {
				t.Fatal("verified")
			}
		})
	}
}

func TestTwilioErrorCode(t *testing.T) {
	tests := []struct {
		code   int
		want   ErrorCode
		wantOK bool
	}{
		{30003, Expired, true},
		{30004, Blocked, true},
		{30007, Blocked, true},
		{21610, Blocked, true},
		{30005, InvalidRecipient, true},
		{30006, InvalidRecipient, true},
		{21211, InvalidRecipient, true},
		{30008, Undeliverable, true},
		{20003, "", false}, // authentication: the account, not the recipient
	}
	for _, tt := range tests {
		got, ok := TwilioErrorCode(tt.code)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("TwilioErrorCode(%d) = %q, %v; want %q, %v", tt.code, got, ok, tt.want, tt.wantOK)
		}
	}
}

func TestTwilioFailure(t *testing.T) {
	err := twilioFailure(400, []byte(`{"code":21211,"message":"The 'To' number +1 is not a valid phone number."}`))
	code, reason := Classify(err)
	if code != InvalidRecipient || !strings.Contains(reason, "not a valid phone number") {
		t.Fatalf("Classify = %q, %q", code, reason)
	}
	err = twilioFailure(401, []byte(`{"code":20003,"message":"Authenticate"}`))
	if code, _ := Classify(err); code != Undeliverable {
		t.Fatalf("auth failure classified as %q", code)
	}
	if err := twilioFailure(503, []byte("<html>")); !shouldRetry(err) {
		t.Fatalf("503 is not retried: %v", err)
	}
}

func TestClassifyHidesRawErrors(t *testing.T) {
	code, reason := Classify(fmt.Errorf("smtp: connect: dial tcp 10.1.2.3:587: connection refused"))
	if code != Undeliverable || strings.Contains(reason, "10.1.2.3") {
		t.Fatalf("Classify = %q, %q", code, reason)
	}
	wrapped := fmt.Errorf("all providers failed: twilio: %w", &Rejection{Code: Blocked, Reason: "opted out"})
	if code, reason := Classify(wrapped); code != Blocked || reason != "opted out" {
		t.Fatalf("wrapped rejection = %q, %q", code, reason)
	}
}

func TestRecipientRefusal(t *testing.T) {
	var rejection *Rejection
	if !errors.As(recipientRefusal(&textproto.Error{Code: 550, Msg: "no such user"}), &rejection) {
		t.Fatal("550 is not a rejection")
	}
	if errors.As(recipientRefusal(&textproto.Error{Code: 451, Msg: "try later"}), &rejection) {
		t.Fatal("451 (temporary) became a rejection")
	}
}

func TestResendFailure(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   ErrorCode
	}{
		{"bad to field", 422, `{"name":"validation_error","message":"Invalid ` + "`to`" + ` field. The email address needs to follow the ` + "`email@example.com`" + ` format."}`, InvalidRecipient},
		{"to field in words", 422, `{"name":"validation_error","message":"The to field is required."}`, InvalidRecipient},
		{"subject too long", 422, `{"name":"validation_error","message":"Subject is too long."}`, Undeliverable},
		{"from domain not verified", 422, `{"name":"validation_error","message":"The domain is not verified. Please add and verify your domain to send."}`, Undeliverable},
		{"bad key", 401, `{"name":"missing_api_key","message":"Missing API key in the authorization header"}`, Undeliverable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := resendFailure(tt.status, []byte(tt.body))
			if code, _ := Classify(err); code != tt.want {
				t.Fatalf("code = %q, want %q (%v)", code, tt.want, err)
			}
			if tt.want == Undeliverable && strings.Contains(err.Error(), "authorization header") {
				t.Fatalf("provider wording leaked: %v", err)
			}
		})
	}
}
