// Package sends records every POST /send and what became of each message, so
// a retried request is not sent twice and nexxauth can follow delivery: by
// asking (GET /sends/{id}) or by being told (status callbacks).
package sends

import (
	"errors"

	"github.com/google/uuid"

	"github.com/nexxserve/nexxnotify/internal/provider"
)

// Status of one receiver on one channel.
type Status string

const (
	// Sent: a provider accepted it.
	Sent Status = "sent"
	// Delivered: the provider confirmed delivery. Final.
	Delivered Status = "delivered"
	// Failed: not delivered; the error code says why. Final.
	Failed Status = "failed"
	// Skipped: not attempted (no address for the channel, or the channel is off).
	Skipped Status = "skipped"
)

// Overall status of a send.
const (
	Processing     = "processing"
	Completed      = "completed"
	PartialFailure = "partial_failure"
)

var (
	// ErrNotFound means no send has this id.
	ErrNotFound = errors.New("send not found")
	// ErrInProgress means a send with this id is still being dispatched.
	ErrInProgress = errors.New("a send with this id is still in progress")
	// ErrIDTaken means the id was used by another tenant.
	ErrIDTaken = errors.New("send id already used")
)

// Result is what happened to one receiver on one channel.
type Result struct {
	Receiver  string
	Channel   string
	Status    Status
	ErrorCode provider.ErrorCode
	// Error is a short description safe to return to callers.
	Error string
	// Provider, ProfileID and MessageID identify the message to its provider,
	// whose delivery reports name it.
	Provider  string
	ProfileID *uuid.UUID
	MessageID string
}

// Send is a recorded send and its results, in order.
type Send struct {
	ID       string
	TenantID string
	Status   string
	Results  []Result
}

// OverallStatus is partial_failure when any result failed, else completed.
func OverallStatus(results []Result) string {
	for _, r := range results {
		if r.Status == Failed {
			return PartialFailure
		}
	}
	return Completed
}

// Report is a provider's later word on a message it accepted.
type Report struct {
	Status    Status
	ErrorCode provider.ErrorCode
	Error     string
}
