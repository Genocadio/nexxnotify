-- name: GetTenantPolicy :one
SELECT tenant_id, allow_tenant_envs FROM notify_tenant_policies WHERE tenant_id = $1;

-- name: UpsertTenantPolicy :exec
INSERT INTO notify_tenant_policies (tenant_id, allow_tenant_envs, updated_at)
VALUES ($1, $2, now())
ON CONFLICT (tenant_id) DO UPDATE SET allow_tenant_envs = EXCLUDED.allow_tenant_envs, updated_at = now();

-- name: ListChannelSettings :many
SELECT channel, enabled FROM notify_channel_settings
WHERE scope = $1 AND tenant_id IS NOT DISTINCT FROM sqlc.narg('tenant_id')
ORDER BY channel;

-- name: GetChannelSetting :one
SELECT enabled FROM notify_channel_settings
WHERE scope = $1 AND tenant_id IS NOT DISTINCT FROM sqlc.narg('tenant_id') AND channel = $2;

-- name: UpsertChannelSetting :exec
INSERT INTO notify_channel_settings (scope, tenant_id, channel, enabled, updated_at)
VALUES ($1, sqlc.narg('tenant_id'), $2, $3, now())
ON CONFLICT (scope, tenant_id, channel) DO UPDATE SET enabled = EXCLUDED.enabled, updated_at = now();

-- name: ListProviderProfiles :many
SELECT id, scope, tenant_id, channel, provider, name, config, config_sealed, enabled, is_default
FROM notify_provider_profiles
WHERE scope = $1 AND tenant_id IS NOT DISTINCT FROM sqlc.narg('tenant_id')
ORDER BY channel, is_default DESC, updated_at DESC;

-- name: GetProviderProfile :one
SELECT id, scope, tenant_id, channel, provider, name, config, config_sealed, enabled, is_default
FROM notify_provider_profiles WHERE id = $1;

-- name: PickProviderProfile :one
-- The profile a send uses: the default first, then the most recently changed.
SELECT id, scope, tenant_id, channel, provider, name, config, config_sealed, enabled, is_default
FROM notify_provider_profiles
WHERE scope = $1 AND tenant_id IS NOT DISTINCT FROM sqlc.narg('tenant_id') AND channel = $2 AND enabled
ORDER BY is_default DESC, updated_at DESC
LIMIT 1;

-- name: ClearDefaultProfiles :exec
UPDATE notify_provider_profiles SET is_default = false
WHERE scope = $1 AND tenant_id IS NOT DISTINCT FROM sqlc.narg('tenant_id') AND channel = $2;

-- name: UpsertProviderProfile :execrows
INSERT INTO notify_provider_profiles (id, scope, tenant_id, channel, provider, name, config, config_sealed,
                                      enabled, is_default, updated_at)
VALUES ($1, $2, sqlc.narg('tenant_id'), $3, $4, $5, '{}'::jsonb, $6, $7, $8, now())
ON CONFLICT (id) DO UPDATE
SET channel = EXCLUDED.channel, provider = EXCLUDED.provider, name = EXCLUDED.name, config = '{}'::jsonb,
    config_sealed = EXCLUDED.config_sealed, enabled = EXCLUDED.enabled, is_default = EXCLUDED.is_default,
    updated_at = now()
-- A profile keeps its scope and tenant: an id from another tenant is not taken over.
WHERE notify_provider_profiles.scope = EXCLUDED.scope
  AND notify_provider_profiles.tenant_id IS NOT DISTINCT FROM EXCLUDED.tenant_id;

-- name: DeleteProviderProfile :execrows
DELETE FROM notify_provider_profiles
WHERE id = $1 AND scope = $2 AND tenant_id IS NOT DISTINCT FROM sqlc.narg('tenant_id');

-- name: ListProfileSecrets :many
SELECT id, config, config_sealed FROM notify_provider_profiles;

-- name: SealProfileConfig :exec
UPDATE notify_provider_profiles SET config = '{}'::jsonb, config_sealed = $2 WHERE id = $1;
