package notifyconfig

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	db "github.com/nexxserve/nexxnotify/internal/db"
	"github.com/nexxserve/nexxnotify/internal/secrets"
)

// Store reads and writes channel settings, tenant policies and provider
// profiles.
type Store struct {
	pool    *pgxpool.Pool
	queries *db.Queries
	box     *secrets.Box
}

func NewStore(pool *pgxpool.Pool, box *secrets.Box) *Store {
	return &Store{pool: pool, queries: db.New(pool), box: box}
}

// Policy returns a tenant's policy; a tenant without one may not manage its
// own credentials.
func (s *Store) Policy(ctx context.Context, tenantID string) (Policy, error) {
	row, err := s.queries.GetTenantPolicy(ctx, tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Policy{TenantID: tenantID}, nil
	}
	if err != nil {
		return Policy{}, fmt.Errorf("get tenant policy: %w", err)
	}
	return Policy{TenantID: row.TenantID, AllowTenantEnvs: row.AllowTenantEnvs}, nil
}

func (s *Store) SetPolicy(ctx context.Context, p Policy) error {
	err := s.queries.UpsertTenantPolicy(ctx, db.UpsertTenantPolicyParams{TenantID: p.TenantID, AllowTenantEnvs: p.AllowTenantEnvs})
	if err != nil {
		return fmt.Errorf("save tenant policy: %w", err)
	}
	return nil
}

// ChannelSettings lists every channel in a scope. A channel never set is off,
// except email in the global scope.
func (s *Store) ChannelSettings(ctx context.Context, scope Scope) ([]ChannelSetting, error) {
	rows, err := s.queries.ListChannelSettings(ctx, db.ListChannelSettingsParams{Scope: scope.Name(), TenantID: scope.tenant()})
	if err != nil {
		return nil, fmt.Errorf("list channel settings: %w", err)
	}
	set := make(map[string]bool, len(rows))
	for _, row := range rows {
		set[row.Channel] = row.Enabled
	}
	out := make([]ChannelSetting, 0, len(channels))
	for _, ch := range channels {
		enabled, ok := set[ch]
		if !ok {
			enabled = ch == "email" && scope.TenantID == ""
		}
		out = append(out, ChannelSetting{Channel: ch, Enabled: enabled})
	}
	return out, nil
}

func (s *Store) SetChannel(ctx context.Context, scope Scope, channel string, enabled bool) error {
	if !ValidChannel(channel) {
		return fmt.Errorf("%w: unknown channel %q", ErrInvalid, channel)
	}
	err := s.queries.UpsertChannelSetting(ctx, db.UpsertChannelSettingParams{
		Scope: scope.Name(), TenantID: scope.tenant(), Channel: channel, Enabled: enabled,
	})
	if err != nil {
		return fmt.Errorf("save channel setting: %w", err)
	}
	return nil
}

// ChannelEnabled applies a tenant's own setting when it has one, else the
// global one; email is on and the others off when neither is set.
func (s *Store) ChannelEnabled(ctx context.Context, channel, tenantID string) (bool, error) {
	scopes := []Scope{{}}
	if tenantID != "" {
		scopes = []Scope{{TenantID: tenantID}, {}}
	}
	for _, scope := range scopes {
		enabled, err := s.queries.GetChannelSetting(ctx, db.GetChannelSettingParams{
			Scope: scope.Name(), TenantID: scope.tenant(), Channel: channel,
		})
		if err == nil {
			return enabled, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return false, fmt.Errorf("get channel setting: %w", err)
		}
	}
	return channel == "email", nil
}
