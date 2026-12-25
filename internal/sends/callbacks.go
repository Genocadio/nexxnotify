package sends

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/nexxserve/nexxnotify/internal/db"
)

// callbackBackoff is the wait before each retry of a callback nexxauth did not
// accept; after the last one the callback is dropped (nexxauth still polls).
var callbackBackoff = []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

const (
	callbackBatch = 50
	callbackLease = 2 * time.Minute
)

// Notifier pushes status changes to nexxauth (POST
// /integrations/nexxnotify/delivery-status), signed with the shared secret.
type Notifier struct {
	queries *db.Queries
	client  *http.Client
	url     string
	secrets []string
	log     *slog.Logger
}

// NewNotifier returns nil when no callback URL is configured.
func NewNotifier(queries *db.Queries, url string, secrets []string, log *slog.Logger) *Notifier {
	if url == "" {
		return nil
	}
	return &Notifier{queries: queries, client: &http.Client{Timeout: 10 * time.Second}, url: url, secrets: secrets, log: log}
}

type callbackBody struct {
	Type       string  `json:"type"`
	SendID     string  `json:"send_id"`
	TenantID   *string `json:"tenant_id"`
	Channel    string  `json:"channel"`
	Receiver   string  `json:"receiver"`
	Status     string  `json:"status"`
	ErrorCode  *string `json:"error_code"`
	OccurredAt string  `json:"occurred_at"`
}

// RunOnce sends the callbacks that are due and returns how many it handled.
func (n *Notifier) RunOnce(ctx context.Context) (int, error) {
	due, err := n.queries.LeaseDueCallbacks(ctx, db.LeaseDueCallbacksParams{
		Lease: pgtype.Interval{Microseconds: callbackLease.Microseconds(), Valid: true},
		Batch: callbackBatch,
	})
	if err != nil {
		return 0, fmt.Errorf("lease callbacks: %w", err)
	}
	for _, row := range due {
		if err := n.deliver(ctx, row); err != nil {
			return 0, err
		}
	}
	return len(due), nil
}

func (n *Notifier) deliver(ctx context.Context, row db.LeaseDueCallbacksRow) error {
	status, err := n.post(ctx, row)
	switch {
	case err == nil && (status == http.StatusNoContent || status == http.StatusOK || status == http.StatusBadRequest || status == http.StatusNotFound):
		if status == http.StatusBadRequest || status == http.StatusNotFound {
			n.log.Warn("nexxauth refused a status callback; not retrying", "send_id", row.SendID, "http_status", status)
		}
		return n.complete(ctx, row.ID)
	case int(row.CallbackAttempts) >= len(callbackBackoff):
		n.log.Error("status callback dropped after retries", "send_id", row.SendID, "http_status", status, "error", err)
		return n.complete(ctx, row.ID)
	default:
		n.log.Warn("status callback failed; will retry", "send_id", row.SendID, "http_status", status, "error", err)
		next := time.Now().Add(callbackBackoff[row.CallbackAttempts])
		if err := n.queries.RetryCallback(ctx, db.RetryCallbackParams{ID: row.ID, DueAt: pgtype.Timestamptz{Time: next, Valid: true}}); err != nil {
			return fmt.Errorf("reschedule callback: %w", err)
		}
		return nil
	}
}

func (n *Notifier) complete(ctx context.Context, id int64) error {
	if err := n.queries.CompleteCallback(ctx, id); err != nil {
		return fmt.Errorf("complete callback: %w", err)
	}
	return nil
}

// post sends one callback and returns nexxauth's HTTP status.
func (n *Notifier) post(ctx context.Context, row db.LeaseDueCallbacksRow) (int, error) {
	body, err := json.Marshal(bodyFor(row))
	if err != nil {
		return 0, fmt.Errorf("encode callback: %w", err)
	}
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.url, bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("build callback request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Nexxnotify-Timestamp", timestamp)
	req.Header.Set("X-Nexxnotify-Signature", Sign(n.secrets, timestamp, body))
	resp, err := n.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("post callback: %w", err)
	}
	// The answer's body carries nothing we use; drain it so the connection is reused.
	_, drainErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if closeErr := resp.Body.Close(); closeErr != nil || drainErr != nil {
		n.log.Debug("callback response not fully read", "drain_error", drainErr, "close_error", closeErr)
	}
	return resp.StatusCode, nil
}

func bodyFor(row db.LeaseDueCallbacksRow) callbackBody {
	b := callbackBody{
		Type: "send.status", SendID: row.SendID, Channel: row.Channel, Receiver: row.Receiver,
		Status: row.Status, OccurredAt: row.UpdatedAt.Time.UTC().Format(time.RFC3339),
	}
	if row.TenantID.Valid {
		b.TenantID = &row.TenantID.String
	}
	if row.ErrorCode.Valid {
		b.ErrorCode = &row.ErrorCode.String
	}
	return b
}

// Sign returns X-Nexxnotify-Signature for body sent at timestamp: one
// "v1=<hex HMAC-SHA256(secret, timestamp.body)>" per secret, so the secret can
// be rotated without a gap.
func Sign(secrets []string, timestamp string, body []byte) string {
	parts := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(timestamp + "."))
		mac.Write(body)
		parts = append(parts, "v1="+hex.EncodeToString(mac.Sum(nil)))
	}
	return strings.Join(parts, ", ")
}
