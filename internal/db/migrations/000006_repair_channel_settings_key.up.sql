-- Migration 000004 was edited after some databases had already applied an
-- earlier version, and an applied migration never runs again. Those databases
-- have notify_channel_settings without its unique key, so every
-- ON CONFLICT (scope, tenant_id, channel) upsert fails with SQLSTATE 42P10.
-- This brings the table to 000004's current shape whatever state it is in;
-- on a database that already has that shape it changes nothing.

-- 1. Drop any other primary key or unique rule (a primary key would also keep
--    tenant_id NOT NULL, which global rows cannot meet).
DO $$
DECLARE r record;
BEGIN
    FOR r IN
        SELECT conname FROM pg_constraint
        WHERE conrelid = 'notify_channel_settings'::regclass
          AND contype IN ('p', 'u') AND conname <> 'notify_channel_settings_key'
    LOOP
        EXECUTE format('ALTER TABLE notify_channel_settings DROP CONSTRAINT %I', r.conname);
    END LOOP;
    FOR r IN
        SELECT i.relname FROM pg_index x JOIN pg_class i ON i.oid = x.indexrelid
        WHERE x.indrelid = 'notify_channel_settings'::regclass AND x.indisunique
          AND NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conindid = x.indexrelid)
    LOOP
        EXECUTE format('DROP INDEX %I', r.relname);
    END LOOP;
END $$;

-- 2. Global rows carry no tenant; tenant rows must name one.
ALTER TABLE notify_channel_settings ALTER COLUMN tenant_id DROP NOT NULL;
UPDATE notify_channel_settings SET tenant_id = NULL WHERE scope = 'global' AND tenant_id IS NOT NULL;
DELETE FROM notify_channel_settings WHERE scope = 'tenant' AND (tenant_id IS NULL OR tenant_id = '');

-- 3. Keep the latest row of any duplicates the missing key let in.
DELETE FROM notify_channel_settings a
USING notify_channel_settings b
WHERE a.scope = b.scope AND a.tenant_id IS NOT DISTINCT FROM b.tenant_id AND a.channel = b.channel
  AND (a.updated_at, a.ctid) < (b.updated_at, b.ctid);

-- 4. Restore the key and the scope check.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint
                   WHERE conrelid = 'notify_channel_settings'::regclass AND conname = 'notify_channel_settings_key') THEN
        ALTER TABLE notify_channel_settings
            ADD CONSTRAINT notify_channel_settings_key UNIQUE NULLS NOT DISTINCT (scope, tenant_id, channel);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint
                   WHERE conrelid = 'notify_channel_settings'::regclass AND conname = 'notify_channel_settings_tenant_scope_chk') THEN
        ALTER TABLE notify_channel_settings ADD CONSTRAINT notify_channel_settings_tenant_scope_chk
            CHECK ((scope = 'global' AND tenant_id IS NULL) OR (scope = 'tenant' AND tenant_id IS NOT NULL));
    END IF;
END $$;
