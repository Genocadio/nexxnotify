CREATE TABLE IF NOT EXISTS notify_provider_profiles (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    scope           TEXT NOT NULL CHECK (scope IN ('global','tenant')),
    tenant_id       TEXT,
    channel         TEXT NOT NULL CHECK (channel IN ('email','sms','whatsapp','push')),
    provider        TEXT NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
    name            TEXT NOT NULL,
    config          JSONB NOT NULL DEFAULT '{}'::jsonb,
    enabled         BOOLEAN NOT NULL DEFAULT true,
    is_default      BOOLEAN NOT NULL DEFAULT false,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT notify_provider_profiles_tenant_scope_chk
        CHECK ((scope = 'global' AND tenant_id IS NULL) OR (scope = 'tenant' AND tenant_id IS NOT NULL))
);

CREATE INDEX IF NOT EXISTS idx_notify_provider_profiles_scope_channel
    ON notify_provider_profiles(scope, tenant_id, channel);

CREATE UNIQUE INDEX IF NOT EXISTS idx_notify_provider_profiles_default_global
    ON notify_provider_profiles(channel)
    WHERE scope = 'global' AND is_default = true;

CREATE UNIQUE INDEX IF NOT EXISTS idx_notify_provider_profiles_default_tenant
    ON notify_provider_profiles(tenant_id, channel)
    WHERE scope = 'tenant' AND is_default = true;

CREATE TABLE IF NOT EXISTS notify_channel_settings (
    scope           TEXT NOT NULL CHECK (scope IN ('global','tenant')),
    tenant_id       TEXT,
    channel         TEXT NOT NULL CHECK (channel IN ('email','sms','whatsapp','push')),
    enabled         BOOLEAN NOT NULL DEFAULT true,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Global rows have no tenant. A primary key would make tenant_id NOT NULL
    -- and reject them, so uniqueness treats NULLs as equal instead (Postgres 15+).
    CONSTRAINT notify_channel_settings_key UNIQUE NULLS NOT DISTINCT (scope, tenant_id, channel),
    CONSTRAINT notify_channel_settings_tenant_scope_chk
        CHECK ((scope = 'global' AND tenant_id IS NULL) OR (scope = 'tenant' AND tenant_id IS NOT NULL))
);

-- global defaults
INSERT INTO notify_channel_settings (scope, tenant_id, channel, enabled)
VALUES
 ('global', NULL, 'email', true),
 ('global', NULL, 'sms', false),
 ('global', NULL, 'whatsapp', false),
 ('global', NULL, 'push', false)
ON CONFLICT DO NOTHING;

CREATE TABLE IF NOT EXISTS notify_tenant_policies (
    tenant_id           TEXT PRIMARY KEY,
    allow_tenant_envs   BOOLEAN NOT NULL DEFAULT false,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
