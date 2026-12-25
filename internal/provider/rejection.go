package provider

import (
	"errors"
	"fmt"
	"io"
	"net/http"
)

// ErrorCode says why a message was not delivered, in the vocabulary nexxauth
// understands (its docs/NEXXNOTIFY_DELIVERY_STATUS.md).
type ErrorCode string

const (
	// InvalidRecipient: the number or address does not exist, is malformed or
	// cannot receive this channel (a landline for SMS, a hard bounce).
	InvalidRecipient ErrorCode = "invalid_recipient"
	// Blocked: a carrier or spam filter refused it, or the recipient opted out.
	Blocked ErrorCode = "blocked"
	// Expired: the recipient was unreachable until the provider gave up.
	Expired ErrorCode = "expired"
	// Undeliverable: any other failure.
	Undeliverable ErrorCode = "undeliverable"
)

// Rejection is a provider refusing a message for a reason tied to the
// recipient. Reason is the provider's own short wording, safe to show callers.
type Rejection struct {
	Code   ErrorCode
	Reason string
}

func (r *Rejection) Error() string {
	return fmt.Sprintf("rejected (%s): %s", r.Code, r.Reason)
}

// Classify returns the error code and a caller-safe description for a send
// error: a Rejection keeps its own, anything else is "undeliverable" with a
// generic description, since raw errors can hold provider responses or hosts.
func Classify(err error) (ErrorCode, string) {
	var rejection *Rejection
	if errors.As(err, &rejection) {
		return rejection.Code, rejection.Reason
	}
	return Undeliverable, "the provider could not send the message"
}

// readResponse reads up to 1 MiB of an HTTP response body and closes it.
func readResponse(resp *http.Response) ([]byte, error) {
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	closeErr := resp.Body.Close()
	if readErr != nil {
		return nil, fmt.Errorf("read response: %w", readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close response: %w", closeErr)
	}
	return body, nil
}
