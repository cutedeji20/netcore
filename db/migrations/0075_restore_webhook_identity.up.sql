-- The webhook queue requires stable row identities and atomic deduplication.
-- Refuse to repair ambiguous data instead of discarding or changing events.
BEGIN;
SET LOCAL lock_timeout = '5s';
LOCK TABLE public.webhook_events IN SHARE ROW EXCLUSIVE MODE;

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM public.webhook_events WHERE id IS NULL OR provider IS NULL OR event_id IS NULL) THEN
    RAISE EXCEPTION 'webhook identity contains nulls; investigate before restoring constraints';
  END IF;
  IF EXISTS (SELECT 1 FROM public.webhook_events GROUP BY id HAVING count(*) > 1) THEN
    RAISE EXCEPTION 'duplicate webhook row IDs; investigate before restoring primary key';
  END IF;
  IF EXISTS (SELECT 1 FROM public.webhook_events GROUP BY provider, event_id HAVING count(*) > 1) THEN
    RAISE EXCEPTION 'duplicate webhook event identities; investigate before restoring uniqueness';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'public.webhook_events'::regclass AND contype = 'p') THEN
    ALTER TABLE public.webhook_events ADD CONSTRAINT webhook_events_pkey PRIMARY KEY (id);
  ELSIF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conrelid = 'public.webhook_events'::regclass AND contype = 'p'
      AND conkey = ARRAY[(SELECT attnum FROM pg_attribute WHERE attrelid = 'public.webhook_events'::regclass AND attname = 'id')]::smallint[]
  ) THEN
    RAISE EXCEPTION 'unexpected webhook primary key; investigate before proceeding';
  END IF;
  IF NOT EXISTS (
    SELECT 1 FROM pg_index i
    WHERE i.indrelid = 'public.webhook_events'::regclass
      AND i.indisunique AND i.indisvalid AND i.indisready
      AND i.indpred IS NULL AND i.indexprs IS NULL AND i.indnkeyatts = 2
      AND i.indkey[0] = (SELECT attnum FROM pg_attribute WHERE attrelid = i.indrelid AND attname = 'provider')
      AND i.indkey[1] = (SELECT attnum FROM pg_attribute WHERE attrelid = i.indrelid AND attname = 'event_id')
  ) THEN
    ALTER TABLE public.webhook_events ADD CONSTRAINT webhook_events_provider_event_id_key UNIQUE (provider, event_id);
  END IF;
END $$;
COMMIT;
