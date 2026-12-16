-- Durable, retryable targets for NAS Disconnect-Request/CoA delivery.
BEGIN;

CREATE TABLE device_disconnect_requests (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id          uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    device_id          uuid NOT NULL,
    session_id         uuid NOT NULL,
    nas_ip_address      inet NOT NULL,
    acct_session_id     text,
    acct_unique_id      text,
    status              text NOT NULL DEFAULT 'QUEUED'
        CHECK (status IN ('QUEUED','SENT','FAILED')),
    attempts            integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at     timestamptz NOT NULL DEFAULT now(),
    sent_at             timestamptz,
    last_error          text,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT device_disconnect_device_tenant_fkey
        FOREIGN KEY (tenant_id, device_id) REFERENCES devices (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT device_disconnect_session_tenant_fkey
        FOREIGN KEY (tenant_id, session_id) REFERENCES sessions (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT device_disconnect_identity_unique UNIQUE (tenant_id, session_id)
);

CREATE INDEX device_disconnect_pending_idx
    ON device_disconnect_requests (next_attempt_at, created_at)
    WHERE status = 'QUEUED';

ALTER TABLE device_disconnect_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE device_disconnect_requests FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON device_disconnect_requests
    USING (tenant_id = current_tenant_id())
    WITH CHECK (tenant_id = current_tenant_id());

GRANT SELECT, INSERT, UPDATE ON device_disconnect_requests TO netcore_app_rw;

COMMIT;
