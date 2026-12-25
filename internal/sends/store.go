package sends

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/nexxserve/nexxnotify/internal/db"
	"github.com/nexxserve/nexxnotify/internal/provider"
)

// Store keeps sends in Postgres.
type Store struct {
	queries *db.Queries
}

func NewStore(queries *db.Queries) *Store {
	return &Store{queries: queries}
}

// Begin records a new send under id, or a fresh id when it is empty. When the
// id was already used by the same tenant, the earlier send is returned and
// nothing should be sent again.
func (s *Store) Begin(ctx context.Context, id, tenantID, flowID string) (string, *Send, error) {
	if id == "" {
		id = uuid.NewString()
	}
	rows, err := s.queries.CreateSend(ctx, db.CreateSendParams{ID: id, TenantID: text(tenantID), FlowID: flowID})
	if err != nil {
		return "", nil, fmt.Errorf("create send: %w", err)
	}
	if rows == 1 {
		return id, nil, nil
	}
	earlier, err := s.Get(ctx, id)
	if err != nil {
		return "", nil, err
	}
	if earlier.TenantID != tenantID {
		return "", nil, ErrIDTaken
	}
	if earlier.Status == Processing {
		return "", nil, ErrInProgress
	}
	return id, earlier, nil
}

// Record stores the result at position in a send.
func (s *Store) Record(ctx context.Context, sendID string, position int, r Result) error {
	err := s.queries.AddSendResult(ctx, db.AddSendResultParams{
		SendID: sendID, Position: int32(position), Receiver: r.Receiver, Channel: r.Channel, Status: string(r.Status),
		ErrorCode: text(string(r.ErrorCode)), Error: text(r.Error), Provider: text(r.Provider),
		ProfileID: r.ProfileID, ProviderMessageID: text(r.MessageID),
	})
	if err != nil {
		return fmt.Errorf("record send result: %w", err)
	}
	return nil
}

// Finish marks a send dispatched with its overall status.
func (s *Store) Finish(ctx context.Context, sendID, status string) error {
	if err := s.queries.FinishSend(ctx, db.FinishSendParams{ID: sendID, Status: status}); err != nil {
		return fmt.Errorf("finish send: %w", err)
	}
	return nil
}

// Get returns a send with the latest status of each result.
func (s *Store) Get(ctx context.Context, id string) (*Send, error) {
	row, err := s.queries.GetSend(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get send: %w", err)
	}
	rows, err := s.queries.ListSendResults(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list send results: %w", err)
	}
	send := &Send{ID: row.ID, TenantID: row.TenantID.String, Status: row.Status, Results: make([]Result, 0, len(rows))}
	for _, r := range rows {
		send.Results = append(send.Results, Result{
			Receiver: r.Receiver, Channel: r.Channel, Status: Status(r.Status),
			ErrorCode: provider.ErrorCode(r.ErrorCode.String), Error: r.Error.String,
			Provider: r.Provider.String, MessageID: r.ProviderMessageID.String,
		})
	}
	return send, nil
}

// MessageRef is a stored message as a provider's delivery report names it.
type MessageRef struct {
	ResultID  int64
	ProfileID *uuid.UUID
}

// FindMessage looks a provider's message id up; ErrNotFound when it is not ours.
func (s *Store) FindMessage(ctx context.Context, providerName, messageID string) (MessageRef, error) {
	row, err := s.queries.GetResultByProviderMessage(ctx, db.GetResultByProviderMessageParams{
		Provider: text(providerName), ProviderMessageID: text(messageID),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return MessageRef{}, ErrNotFound
	}
	if err != nil {
		return MessageRef{}, fmt.Errorf("find message: %w", err)
	}
	return MessageRef{ResultID: row.ID, ProfileID: row.ProfileID}, nil
}

// Apply records a delivery report. It returns false when nothing changed: the
// status was already final or already this one. notify queues a status
// callback for the change.
func (s *Store) Apply(ctx context.Context, resultID int64, report Report, notify bool) (bool, error) {
	rows, err := s.queries.UpdateResultStatus(ctx, db.UpdateResultStatusParams{
		ID: resultID, Status: string(report.Status), ErrorCode: text(string(report.ErrorCode)),
		Error: text(report.Error), Notify: notify,
	})
	if err != nil {
		return false, fmt.Errorf("apply delivery report: %w", err)
	}
	return rows == 1, nil
}

// Prune deletes sends older than retention.
func (s *Store) Prune(ctx context.Context, retention time.Duration) (int64, error) {
	n, err := s.queries.PruneSends(ctx, pgtype.Timestamptz{Time: time.Now().Add(-retention), Valid: true})
	if err != nil {
		return 0, fmt.Errorf("prune sends: %w", err)
	}
	return n, nil
}

func text(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: s != ""}
}
