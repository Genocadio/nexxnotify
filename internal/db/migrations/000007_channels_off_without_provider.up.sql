-- A channel is turned on only once a provider can send it, and only on
-- purpose. Migration 000004 seeded global email as on; switch it, and any other
-- channel, off where no enabled profile in reach could send it. (A provider
-- set in the environment is not visible here: such a channel is turned on
-- again once, from the console.)
UPDATE notify_channel_settings s
SET enabled = false, updated_at = now()
WHERE s.enabled
  AND NOT EXISTS (
    SELECT 1 FROM notify_provider_profiles p
    WHERE p.channel = s.channel AND p.enabled
      AND ((p.scope = 'global' AND p.tenant_id IS NULL)
        OR (s.scope = 'tenant' AND p.scope = 'tenant' AND p.tenant_id = s.tenant_id))
  );
