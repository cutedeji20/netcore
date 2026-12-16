-- Allow the admin device de-authentication workflow to close an active
-- session without misclassifying it as a normal accounting STOP.
BEGIN;

ALTER TABLE sessions
    DROP CONSTRAINT IF EXISTS sessions_close_reason_check;

ALTER TABLE sessions
    ADD CONSTRAINT sessions_close_reason_check
    CHECK (close_reason IN ('STOP','ACCT_ON_OFF','REAPER','ADMIN','DEVICE_DEAUTH'));

COMMIT;
