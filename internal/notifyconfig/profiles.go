package notifyconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nexxserve/nexxnotify/internal/config"
	db "github.com/nexxserve/nexxnotify/internal/db"
)

// Profiles lists a scope's profiles with their secrets masked.
func (s *Store) Profiles(ctx context.Context, scope Scope) ([]Profile, error) {
	rows, err := s.queries.ListProviderProfiles(ctx, db.ListProviderProfilesParams{Scope: scope.Name(), TenantID: scope.tenant()})
	if err != nil {
		return nil, fmt.Errorf("list profiles: %w", err)
	}
	out := make([]Profile, 0, len(rows))
	for _, row := range rows {
		cfg, err := s.openConfig(row.Config, row.ConfigSealed)
		if err != nil {
			return nil, fmt.Errorf("profile %s: %w", row.ID, err)
		}
		p := Profile{
			ID: row.ID.String(), Scope: row.Scope, Channel: row.Channel, Provider: row.Provider, Name: row.Name,
			Config: maskConfig(cfg), Enabled: row.Enabled, IsDefault: row.IsDefault,
		}
		if row.TenantID.Valid {
			p.TenantID = &row.TenantID.String
		}
		out = append(out, p)
	}
	return out, nil
}

// SaveProfile creates or replaces a profile and returns its id. ErrNotFound
// means the id belongs to another scope.
func (s *Store) SaveProfile(ctx context.Context, in ProfileInput) (string, error) {
	id, err := validateProfile(&in)
	if err != nil {
		return "", err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin: %w", err)
	}
	defer rollback(ctx, tx)
	q := s.queries.WithTx(tx)

	stored, err := s.storedConfig(ctx, q, id, in.Scope)
	if err != nil {
		return "", err
	}
	sealed, err := s.sealConfig(mergeConfig(in.Config, stored))
	if err != nil {
		return "", err
	}
	if in.IsDefault {
		err := q.ClearDefaultProfiles(ctx, db.ClearDefaultProfilesParams{Scope: in.Scope.Name(), TenantID: in.Scope.tenant(), Channel: in.Channel})
		if err != nil {
			return "", fmt.Errorf("clear default profiles: %w", err)
		}
	}
	rows, err := q.UpsertProviderProfile(ctx, db.UpsertProviderProfileParams{
		ID: id, Scope: in.Scope.Name(), TenantID: in.Scope.tenant(), Channel: in.Channel, Provider: in.Provider,
		Name: in.Name, ConfigSealed: pgtype.Text{String: sealed, Valid: true}, Enabled: in.Enabled, IsDefault: in.IsDefault,
	})
	if err != nil {
		return "", fmt.Errorf("save profile: %w", err)
	}
	if rows == 0 {
		return "", ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit: %w", err)
	}
	return id.String(), nil
}

func validateProfile(in *ProfileInput) (uuid.UUID, error) {
	in.Channel = strings.ToLower(strings.TrimSpace(in.Channel))
	in.Provider = strings.ToLower(strings.TrimSpace(in.Provider))
	in.Name = strings.TrimSpace(in.Name)
	if in.Channel == "" || in.Provider == "" || in.Name == "" {
		return uuid.Nil, fmt.Errorf("%w: channel, provider and name are required", ErrInvalid)
	}
	if !supports(in.Provider, in.Channel) {
		return uuid.Nil, fmt.Errorf("%w: provider %q cannot send %q", ErrInvalid, in.Provider, in.Channel)
	}
	if in.Config == nil {
		in.Config = map[string]string{}
	}
	if in.Provider == "smtp" {
		if _, _, err := config.SMTPConnection(in.Config["security"], in.Config["port"]); err != nil {
			return uuid.Nil, fmt.Errorf("%w: %s", ErrInvalid, strings.TrimPrefix(err.Error(), "smtp: "))
		}
	}
	if strings.TrimSpace(in.ID) == "" {
		return uuid.New(), nil
	}
	id, err := uuid.Parse(strings.TrimSpace(in.ID))
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: id is not a UUID", ErrInvalid)
	}
	return id, nil
}

// storedConfig is the current config of profile id when it exists in scope.
func (s *Store) storedConfig(ctx context.Context, q *db.Queries, id uuid.UUID, scope Scope) (map[string]string, error) {
	row, err := q.GetProviderProfile(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get profile: %w", err)
	}
	if row.Scope != scope.Name() || row.TenantID != scope.tenant() {
		return nil, ErrNotFound
	}
	return s.openConfig(row.Config, row.ConfigSealed)
}

// DeleteProfile removes a profile from scope; ErrNotFound when it is not there.
func (s *Store) DeleteProfile(ctx context.Context, id string, scope Scope) error {
	parsed, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return ErrNotFound
	}
	rows, err := s.queries.DeleteProviderProfile(ctx, db.DeleteProviderProfileParams{ID: parsed, Scope: scope.Name(), TenantID: scope.tenant()})
	if err != nil {
		return fmt.Errorf("delete profile: %w", err)
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// Resolve picks the profile a send on channel uses: the tenant's own, else the
// global one. nil means none is configured and the environment's providers send.
func (s *Store) Resolve(ctx context.Context, channel, tenantID string) (*Resolved, error) {
	scopes := []Scope{{}}
	if tenantID != "" {
		scopes = []Scope{{TenantID: tenantID}, {}}
	}
	for _, scope := range scopes {
		row, err := s.queries.PickProviderProfile(ctx, db.PickProviderProfileParams{Scope: scope.Name(), TenantID: scope.tenant(), Channel: channel})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("pick profile: %w", err)
		}
		cfg, err := s.openConfig(row.Config, row.ConfigSealed)
		if err != nil {
			return nil, fmt.Errorf("profile %s: %w", row.ID, err)
		}
		return &Resolved{ID: row.ID, Provider: row.Provider, Config: cfg}, nil
	}
	return nil, nil
}

// ProfileForTest returns one of scope's profiles with its credentials in clear
// and its channel, whether or not it is enabled, so an admin can try it before
// turning anything on. ErrNotFound means scope has no profile with that id.
func (s *Store) ProfileForTest(ctx context.Context, id string, scope Scope) (*Resolved, string, error) {
	parsed, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return nil, "", ErrNotFound
	}
	row, err := s.queries.GetProviderProfile(ctx, parsed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", fmt.Errorf("get profile: %w", err)
	}
	if row.Scope != scope.Name() || row.TenantID != scope.tenant() {
		return nil, "", ErrNotFound
	}
	cfg, err := s.openConfig(row.Config, row.ConfigSealed)
	if err != nil {
		return nil, "", fmt.Errorf("profile %s: %w", row.ID, err)
	}
	return &Resolved{ID: row.ID, Provider: row.Provider, Config: cfg}, row.Channel, nil
}

// ProfileConfig returns a profile's credentials in clear, to check the
// signature on its provider's delivery reports.
func (s *Store) ProfileConfig(ctx context.Context, id uuid.UUID) (map[string]string, error) {
	row, err := s.queries.GetProviderProfile(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get profile: %w", err)
	}
	return s.openConfig(row.Config, row.ConfigSealed)
}

func rollback(ctx context.Context, tx pgx.Tx) {
	// After a commit this reports ErrTxClosed, which is expected.
	if err := tx.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		slog.Warn("notifyconfig: rollback", "error", err)
	}
}

func decodeConfig(raw []byte) (map[string]string, error) {
	cfg := map[string]string{}
	if len(raw) == 0 {
		return cfg, nil
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	return cfg, nil
}
