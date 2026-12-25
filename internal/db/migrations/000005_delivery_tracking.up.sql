-- Every POST /send, so a retried request is answered from here instead of
-- sending twice, and so nexxauth can ask about it later (GET /sends/{id}).
CREATE TABLE sends (
    id          TEXT PRIMARY KEY,
    tenant_id   TEXT,
    flow_id     TEXT NOT NULL,
    -- processing while the request is being dispatched, then completed or partial_failure
    status      TEXT NOT NULL CHECK (status IN ('processing', 'completed', 'partial_failure')),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_sends_created_at ON sends (created_at);

-- One receiver on one channel. Status follows nexxauth's vocabulary
-- (docs/delivery-status.md): sent, delivered and failed; skipped when the
-- receiver had no address or the channel was off.
CREATE TABLE send_results (
    id                   BIGSERIAL PRIMARY KEY,
    send_id              TEXT NOT NULL REFERENCES sends (id) ON DELETE CASCADE,
    position             INT NOT NULL,
    receiver             TEXT NOT NULL,
    channel              TEXT NOT NULL,
    status               TEXT NOT NULL CHECK (status IN ('sent', 'delivered', 'failed', 'skipped')),
    error_code           TEXT CHECK (error_code IN ('invalid_recipient', 'blocked', 'expired', 'undeliverable')),
    error                TEXT,
    provider             TEXT,
    -- The provider profile that sent it (NULL = the environment's providers);
    -- its credentials check the provider's delivery reports.
    profile_id           UUID,
    provider_message_id  TEXT,
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Status callback to nexxauth: due when set, retried with backoff.
    callback_due_at      TIMESTAMPTZ,
    callback_attempts    INT NOT NULL DEFAULT 0,
    UNIQUE (send_id, position)
);

CREATE UNIQUE INDEX idx_send_results_provider_message
    ON send_results (provider, provider_message_id)
    WHERE provider_message_id IS NOT NULL;

CREATE INDEX idx_send_results_callback_due
    ON send_results (callback_due_at)
    WHERE callback_due_at IS NOT NULL;

-- Token ids (jti) already accepted, shared by every instance so a captured
-- token cannot be replayed against another one.
CREATE TABLE used_token_ids (
    jti         TEXT PRIMARY KEY,
    expires_at  TIMESTAMPTZ NOT NULL
);

CREATE INDEX idx_used_token_ids_expires_at ON used_token_ids (expires_at);

-- Provider credentials, encrypted with NEXXNOTIFY_ENCRYPTION_KEY. The plaintext
-- config column is emptied at start-up once a row is sealed.
ALTER TABLE notify_provider_profiles ADD COLUMN config_sealed TEXT;
