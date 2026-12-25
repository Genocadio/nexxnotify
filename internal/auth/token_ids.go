package auth

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/nexxserve/nexxnotify/internal/db"
)

// TokenIDs records the ids of accepted tokens in Postgres, so a token is
// accepted once across every instance of the service.
type TokenIDs struct {
	queries *db.Queries
}

func NewTokenIDs(queries *db.Queries) *TokenIDs {
	return &TokenIDs{queries: queries}
}

// Claim records jti until it expires. It returns false when the id was
// already claimed: the token is being replayed.
func (t *TokenIDs) Claim(ctx context.Context, jti string, expires time.Time) (bool, error) {
	rows, err := t.queries.ClaimTokenID(ctx, db.ClaimTokenIDParams{
		Jti:       jti,
		ExpiresAt: pgtype.Timestamptz{Time: expires, Valid: true},
	})
	if err != nil {
		return false, fmt.Errorf("claim token id: %w", err)
	}
	return rows == 1, nil
}

// Prune forgets ids whose tokens have expired; they can no longer be replayed.
func (t *TokenIDs) Prune(ctx context.Context) (int64, error) {
	n, err := t.queries.PruneTokenIDs(ctx)
	if err != nil {
		return 0, fmt.Errorf("prune token ids: %w", err)
	}
	return n, nil
}
