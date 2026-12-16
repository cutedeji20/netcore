-- Device telemetry foundation and device-bound browser sessions.
BEGIN;

-- These tenant/id keys are required by the composite foreign keys below.  The
-- devices and users keys were present in earlier migrations, but production
-- can legitimately have those constraints absent after a rollback or schema
-- restore. Make all prerequisites idempotent here so
-- this migration can repair that drift before adding the new tables.
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'customers'::regclass
          AND conname = 'customers_tenant_id_id_key'
    ) THEN
        ALTER TABLE customers
            ADD CONSTRAINT customers_tenant_id_id_key UNIQUE (tenant_id, id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'devices'::regclass
          AND conname = 'devices_tenant_id_id_key'
    ) THEN
        ALTER TABLE devices
            ADD CONSTRAINT devices_tenant_id_id_key UNIQUE (tenant_id, id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'users'::regclass
          AND conname = 'users_tenant_id_id_key'
    ) THEN
        ALTER TABLE users
            ADD CONSTRAINT users_tenant_id_id_key UNIQUE (tenant_id, id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'tenants'::regclass
          AND contype IN ('p', 'u')
          AND pg_get_constraintdef(oid) IN ('PRIMARY KEY (id)', 'UNIQUE (id)')
    ) THEN
        ALTER TABLE tenants
            ADD CONSTRAINT tenants_id_key UNIQUE (id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'sessions'::regclass
          AND conname = 'sessions_tenant_id_id_key'
    ) THEN
        ALTER TABLE sessions
            ADD CONSTRAINT sessions_tenant_id_id_key UNIQUE (tenant_id, id);
    END IF;
END
$$;

ALTER TABLE auth_sessions
    ADD COLUMN device_id uuid,
    ADD CONSTRAINT auth_sessions_device_tenant_fkey
        FOREIGN KEY (tenant_id, device_id)
        REFERENCES devices (tenant_id, id) ON DELETE SET NULL;

CREATE INDEX auth_sessions_active_device_idx
    ON auth_sessions (tenant_id, device_id, expires_at)
    WHERE invalidated_at IS NULL AND device_id IS NOT NULL;

ALTER TABLE devices
    ADD COLUMN last_seen_source text,
    ADD COLUMN last_user_agent text,
    ADD COLUMN blocked_at timestamptz,
    ADD COLUMN blocked_by uuid,
    ADD COLUMN blocked_reason text,
    ADD COLUMN telemetry_version integer NOT NULL DEFAULT 1
        CHECK (telemetry_version > 0),
    ADD CONSTRAINT devices_blocked_by_tenant_fkey
        FOREIGN KEY (tenant_id, blocked_by)
        REFERENCES users (tenant_id, id) ON DELETE SET NULL;

CREATE TABLE device_telemetry_events (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    device_id     uuid NOT NULL,
    customer_id   uuid NOT NULL,
    event_type    text NOT NULL CHECK (event_type IN (
        'REGISTERED','LOGIN_SEEN','AUTH_ACCEPTED','AUTH_REJECTED',
        'DEAUTH_REQUESTED','DEAUTH_APPLIED','DEAUTH_FAILED','REACTIVATED'
    )),
    source        text NOT NULL CHECK (source IN ('PORTAL','RADIUS','ADMIN')),
    occurred_at   timestamptz NOT NULL DEFAULT now(),
    ip_address    inet,
    user_agent    text CHECK (user_agent IS NULL OR length(user_agent) <= 1024),
    device_metadata jsonb NOT NULL DEFAULT '{}'::jsonb
        CHECK (jsonb_typeof(device_metadata) = 'object'),
    request_id    text,
    actor_type    text CHECK (actor_type IS NULL OR actor_type IN ('SYSTEM','ADMIN','CUSTOMER','GATEWAY')),
    actor_id      uuid,
    created_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT device_telemetry_device_tenant_fkey
        FOREIGN KEY (tenant_id, device_id)
        REFERENCES devices (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT device_telemetry_customer_tenant_fkey
        FOREIGN KEY (tenant_id, customer_id)
        REFERENCES customers (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT device_telemetry_actor_tenant_fkey
        FOREIGN KEY (tenant_id, actor_id)
        REFERENCES users (tenant_id, id) ON DELETE SET NULL
);

CREATE INDEX device_telemetry_device_time_idx
    ON device_telemetry_events (tenant_id, device_id, occurred_at DESC);
CREATE INDEX device_telemetry_type_time_idx
    ON device_telemetry_events (tenant_id, event_type, occurred_at DESC);

ALTER TABLE device_telemetry_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE device_telemetry_events FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON device_telemetry_events
    USING (tenant_id = current_tenant_id())
    WITH CHECK (tenant_id = current_tenant_id());

GRANT SELECT, INSERT ON device_telemetry_events TO netcore_app_rw;

COMMIT;
