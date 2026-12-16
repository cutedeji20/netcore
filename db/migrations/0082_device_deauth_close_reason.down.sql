BEGIN;

ALTER TABLE sessions
    DROP CONSTRAINT IF EXISTS sessions_close_reason_check;

ALTER TABLE sessions
    ADD CONSTRAINT sessions_close_reason_check
    CHECK (close_reason IN ('STOP','ACCT_ON_OFF','REAPER','ADMIN'));

COMMIT;
