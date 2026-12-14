CREATE TABLE IF NOT EXISTS provider_configs (
    provider    TEXT PRIMARY KEY REFERENCES providers(id) ON DELETE CASCADE,
    config      JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS channel_settings (
    channel     TEXT PRIMARY KEY CHECK (channel IN ('email','sms','whatsapp','push')),
    enabled     BOOLEAN NOT NULL DEFAULT true,
    default_provider TEXT REFERENCES providers(id) ON DELETE SET NULL,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO channel_settings (channel, enabled, default_provider)
VALUES ('email', true, NULL), ('sms', false, NULL), ('whatsapp', false, NULL), ('push', false, NULL)
ON CONFLICT (channel) DO NOTHING;
