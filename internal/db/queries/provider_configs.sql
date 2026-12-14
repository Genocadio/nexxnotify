-- name: GetProviderConfig :one
SELECT provider, config, updated_at FROM provider_configs WHERE provider = $1;

-- name: ListProviderConfigs :many
SELECT provider, config, updated_at FROM provider_configs ORDER BY provider;

-- name: UpsertProviderConfig :one
INSERT INTO provider_configs (provider, config, updated_at)
VALUES ($1, $2, now())
ON CONFLICT (provider) DO UPDATE SET config = EXCLUDED.config, updated_at = now()
RETURNING provider, config, updated_at;

-- name: GetChannelSetting :one
SELECT channel, enabled, default_provider, updated_at FROM channel_settings WHERE channel = $1;

-- name: ListChannelSettings :many
SELECT channel, enabled, default_provider, updated_at FROM channel_settings ORDER BY channel;

-- name: UpsertChannelSetting :one
INSERT INTO channel_settings (channel, enabled, default_provider, updated_at)
VALUES ($1, $2, $3, now())
ON CONFLICT (channel) DO UPDATE SET enabled = EXCLUDED.enabled, default_provider = EXCLUDED.default_provider, updated_at = now()
RETURNING channel, enabled, default_provider, updated_at;
