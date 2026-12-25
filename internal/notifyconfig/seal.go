package notifyconfig

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/nexxserve/nexxnotify/internal/db"
)

func (s *Store) sealConfig(cfg map[string]string) (string, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("encode config: %w", err)
	}
	sealed, err := s.box.Seal(raw)
	if err != nil {
		return "", fmt.Errorf("seal config: %w", err)
	}
	return sealed, nil
}

// openConfig reads a profile's credentials: the sealed value when there is
// one, else the plaintext column of a row not yet sealed.
func (s *Store) openConfig(plain []byte, sealed pgtype.Text) (map[string]string, error) {
	if !sealed.Valid {
		return decodeConfig(plain)
	}
	raw, _, err := s.box.Open(sealed.String)
	if err != nil {
		return nil, fmt.Errorf("open config: %w", err)
	}
	return decodeConfig(raw)
}

// Reseal encrypts every profile still stored in clear and re-encrypts those
// sealed with a previous key. It runs at start-up and returns how many rows
// it changed.
func (s *Store) Reseal(ctx context.Context) (int, error) {
	rows, err := s.queries.ListProfileSecrets(ctx)
	if err != nil {
		return 0, fmt.Errorf("list profiles: %w", err)
	}
	changed := 0
	for _, row := range rows {
		cfg, needed, err := s.needsSealing(row)
		if err != nil {
			return changed, fmt.Errorf("profile %s: %w", row.ID, err)
		}
		if !needed {
			continue
		}
		sealed, err := s.sealConfig(cfg)
		if err != nil {
			return changed, fmt.Errorf("profile %s: %w", row.ID, err)
		}
		err = s.queries.SealProfileConfig(ctx, db.SealProfileConfigParams{ID: row.ID, ConfigSealed: pgtype.Text{String: sealed, Valid: true}})
		if err != nil {
			return changed, fmt.Errorf("profile %s: save sealed config: %w", row.ID, err)
		}
		changed++
	}
	return changed, nil
}

func (s *Store) needsSealing(row db.ListProfileSecretsRow) (map[string]string, bool, error) {
	if !row.ConfigSealed.Valid {
		cfg, err := decodeConfig(row.Config)
		return cfg, true, err
	}
	raw, current, err := s.box.Open(row.ConfigSealed.String)
	if err != nil {
		return nil, false, fmt.Errorf("open config: %w", err)
	}
	if current {
		return nil, false, nil
	}
	cfg, err := decodeConfig(raw)
	return cfg, true, err
}
