package sends

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/nexxserve/nexxnotify/internal/provider"
)

func TestTwilioReport(t *testing.T) {
	tests := []struct {
		status, code string
		want         Report
		wantOK       bool
	}{
		{"queued", "", Report{}, false},
		{"sending", "", Report{}, false},
		{"sent", "", Report{Status: Sent}, true},
		{"delivered", "", Report{Status: Delivered}, true},
		{"read", "", Report{Status: Delivered}, true},
		{"undelivered", "30003", Report{Status: Failed, ErrorCode: provider.Expired, Error: "twilio error 30003"}, true},
		{"failed", "30007", Report{Status: Failed, ErrorCode: provider.Blocked, Error: "twilio error 30007"}, true},
		{"failed", "30006", Report{Status: Failed, ErrorCode: provider.InvalidRecipient, Error: "twilio error 30006"}, true},
		{"failed", "99999", Report{Status: Failed, ErrorCode: provider.Undeliverable, Error: "twilio error 99999"}, true},
		{"undelivered", "", Report{Status: Failed, ErrorCode: provider.Undeliverable, Error: "twilio reported the message undelivered"}, true},
	}
	for _, tt := range tests {
		got, ok := TwilioReport(tt.status, tt.code)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("TwilioReport(%q, %q) = %+v, %v; want %+v, %v", tt.status, tt.code, got, ok, tt.want, tt.wantOK)
		}
	}
}

// TestSignMatchesNexxauth checks the format nexxauth's StatusCallbackVerifier
// accepts: v1=<hex HMAC-SHA256(secret, timestamp + "." + body)>, one per secret.
func TestSignMatchesNexxauth(t *testing.T) {
	body := []byte(`{"send_id":"s1"}`)
	mac := hmac.New(sha256.New, []byte("new"))
	mac.Write([]byte("1798188003." + string(body)))
	want := "v1=" + hex.EncodeToString(mac.Sum(nil))

	got := Sign([]string{"new", "old"}, "1798188003", body)
	parts := strings.Split(got, ", ")
	if len(parts) != 2 || parts[0] != want || parts[1] == want {
		t.Fatalf("Sign = %q, want first part %q", got, want)
	}
}

func TestOverallStatus(t *testing.T) {
	if got := OverallStatus([]Result{{Status: Sent}, {Status: Skipped}}); got != Completed {
		t.Fatalf("sent+skipped = %s", got)
	}
	if got := OverallStatus([]Result{{Status: Sent}, {Status: Failed}}); got != PartialFailure {
		t.Fatalf("sent+failed = %s", got)
	}
}
