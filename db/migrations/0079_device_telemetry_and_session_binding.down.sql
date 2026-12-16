BEGIN;

REVOKE SELECT, INSERT ON device_telemetry_events FROM netcore_app_rw;
DROP TABLE IF EXISTS device_telemetry_events;

ALTER TABLE devices
    DROP CONSTRAINT IF EXISTS devices_blocked_by_tenant_fkey,
    DROP COLUMN IF EXISTS telemetry_version,
    DROP COLUMN IF EXISTS blocked_reason,
    DROP COLUMN IF EXISTS blocked_by,
    DROP COLUMN IF EXISTS blocked_at,
    DROP COLUMN IF EXISTS last_user_agent,
    DROP COLUMN IF EXISTS last_seen_source;

DROP INDEX IF EXISTS auth_sessions_active_device_idx;
ALTER TABLE auth_sessions
    DROP CONSTRAINT IF EXISTS auth_sessions_device_tenant_fkey,
    DROP COLUMN IF EXISTS device_id;

ALTER TABLE customers
    DROP CONSTRAINT IF EXISTS customers_tenant_id_id_key;

COMMIT;
