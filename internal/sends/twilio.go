package sends

import (
	"strconv"
	"strings"

	"github.com/nexxserve/nexxnotify/internal/provider"
)

// TwilioReport reads a Twilio status callback's MessageStatus and ErrorCode.
// ok is false for in-between states (queued, sending), which change nothing.
func TwilioReport(messageStatus, errorCode string) (Report, bool) {
	switch strings.ToLower(strings.TrimSpace(messageStatus)) {
	case "sent":
		return Report{Status: Sent}, true
	case "delivered", "read":
		return Report{Status: Delivered}, true
	case "undelivered", "failed", "canceled":
		return Report{Status: Failed, ErrorCode: twilioFailureCode(errorCode), Error: twilioFailureText(errorCode)}, true
	}
	return Report{}, false
}

func twilioFailureCode(errorCode string) provider.ErrorCode {
	n, err := strconv.Atoi(strings.TrimSpace(errorCode))
	if err != nil {
		return provider.Undeliverable
	}
	if code, ok := provider.TwilioErrorCode(n); ok {
		return code
	}
	return provider.Undeliverable
}

func twilioFailureText(errorCode string) string {
	if code := strings.TrimSpace(errorCode); code != "" {
		return "twilio error " + code
	}
	return "twilio reported the message undelivered"
}
